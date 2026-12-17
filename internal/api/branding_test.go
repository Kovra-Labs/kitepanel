package api

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// doRaw sends bytes like the panel's file uploads do.
func (p *testPanel) doRaw(method, path, ctype string, body []byte, hdr ...string) *httptest.ResponseRecorder {
	p.t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.RemoteAddr = "203.0.113.7:5000"
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	if p.tok != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: p.tok})
	}
	if p.csr != "" {
		r.Header.Set("X-CSRF-Token", p.csr)
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	return w
}

func TestPanelName(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	public := func() map[string]any {
		_, out := p.do("GET", "/api/settings/public", nil)
		return out
	}
	if got := public()["panel_name"]; got != "KitePanel" {
		t.Fatalf("default name: %v", got)
	}
	if w, out := p.do("PUT", "/api/settings", map[string]string{"panel_name": "  Acme Hosting  "}); w.Code != 200 || out["panel_name"] != "Acme Hosting" {
		t.Fatalf("save name: %d %v", w.Code, out)
	}
	if got := public()["panel_name"]; got != "Acme Hosting" {
		t.Fatalf("public name: %v", got)
	}
	// The authenticator app shows the panel's name; ":" would split the label.
	p.do("PUT", "/api/settings", map[string]string{"panel_name": "Acme: Panel"})
	if _, out := p.do("POST", "/api/auth/2fa/setup", map[string]string{}); !strings.Contains(out["url"].(string), "issuer=Acme+Panel") {
		t.Fatalf("2FA issuer: %v", out["url"])
	}
	for _, bad := range []string{strings.Repeat("x", 41), "evil\u202eexe", "a\x00b", "line\nbreak", "zero\u200bwidth", "<img src=x>"} {
		if w, _ := p.do("PUT", "/api/settings", map[string]string{"panel_name": bad}); w.Code != 422 {
			t.Errorf("%q accepted: %d", bad, w.Code)
		}
	}
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"panel_name": strings.Repeat("é", 40)}); w.Code != 200 {
		t.Errorf("40 characters refused: %d", w.Code)
	}
	p.do("PUT", "/api/settings", map[string]string{"panel_name": ""})
	if got := public()["panel_name"]; got != "KitePanel" {
		t.Fatalf("empty name should restore the default: %v", got)
	}
}

func TestPanelLogo(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	if w := p.doRaw("GET", "/api/settings/logo", "", nil); w.Code != 404 {
		t.Fatalf("no logo yet: %d", w.Code)
	}
	logo := pngOf(t, 64, 64)
	w := p.doRaw("POST", "/api/settings/logo", "application/octet-stream", logo)
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	_, pub := p.do("GET", "/api/settings/public", nil)
	etag, _ := pub["logo"].(string)
	if len(etag) != 16 {
		t.Fatalf("public settings logo version: %v", pub["logo"])
	}
	if _, all := p.do("GET", "/api/settings", nil); all["logo"] != nil {
		t.Fatal("GET /api/settings returns the logo bytes")
	}

	// Public: the sign-in page shows it before anyone signs in.
	anon := &testPanel{t: t, h: p.h}
	w = anon.doRaw("GET", "/api/settings/logo?v="+etag, "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), logo) {
		t.Fatalf("serve: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("versioned address should cache: %q", cc)
	}
	if cc := anon.doRaw("GET", "/api/settings/logo", "", nil).Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("plain address must revalidate: %q", cc)
	}
	if w := anon.doRaw("GET", "/api/settings/logo", "", nil, "If-None-Match", `"`+etag+`"`); w.Code != 304 {
		t.Fatalf("If-None-Match: %d", w.Code)
	}
	if w := anon.doRaw("POST", "/api/settings/logo", "application/octet-stream", logo); w.Code != 401 {
		t.Fatalf("anonymous upload: %d", w.Code)
	}

	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for name, c := range map[string]struct {
		ctype string
		body  []byte
		want  int
	}{
		"svg":       {"application/octet-stream", svg, 422},
		"html":      {"application/octet-stream", []byte("<html><script>alert(1)</script></html>"), 422},
		"too small": {"application/octet-stream", pngOf(t, 8, 8), 422},
		"too wide":  {"application/octet-stream", pngOf(t, 2049, 16), 422},
		"too big":   {"application/octet-stream", bytes.Repeat([]byte{0}, maxLogoBytes+1), 413},
		"form":      {"application/x-www-form-urlencoded", logo, 415},
		"truncated": {"application/octet-stream", logo[:20], 422},
	} {
		if w := p.doRaw("POST", "/api/settings/logo", c.ctype, c.body); w.Code != c.want {
			t.Errorf("%s: got %d want %d (%s)", name, w.Code, c.want, w.Body)
		}
	}
	// A refused upload keeps the old logo.
	if w := anon.doRaw("GET", "/api/settings/logo", "", nil); !bytes.Equal(w.Body.Bytes(), logo) {
		t.Fatal("refused upload replaced the logo")
	}

	// Changing the logo needs a recent sign-in.
	p.expireSudo()
	if w := p.doRaw("DELETE", "/api/settings/logo", "", nil); w.Code != 403 {
		t.Fatalf("delete without sudo: %d", w.Code)
	}
	p.login("")
	if w := p.doRaw("DELETE", "/api/settings/logo", "", nil); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := anon.doRaw("GET", "/api/settings/logo", "", nil); w.Code != 404 {
		t.Fatalf("after delete: %d", w.Code)
	}
}

func TestPanelLogoNeedsSettingsPermission(t *testing.T) {
	p := newTestPanel(t, auth.RoleDeveloper)
	p.login("")
	if w := p.doRaw("POST", "/api/settings/logo", "application/octet-stream", pngOf(t, 32, 32)); w.Code != 403 {
		t.Fatalf("developer upload: %d", w.Code)
	}
}

func TestWebpSize(t *testing.T) {
	riff := func(chunk string, data []byte) []byte {
		b := append([]byte("RIFF\x00\x00\x00\x00WEBP"+chunk+"\x00\x00\x00\x00"), data...)
		return append(b, make([]byte, 16)...)
	}
	vp8 := make([]byte, 10)
	copy(vp8[3:], []byte{0x9d, 0x01, 0x2a})
	binary.LittleEndian.PutUint16(vp8[6:], 300)
	binary.LittleEndian.PutUint16(vp8[8:], 200)
	vp8l := make([]byte, 5)
	vp8l[0] = 0x2f
	binary.LittleEndian.PutUint32(vp8l[1:], uint32(120-1)|uint32(80-1)<<14)
	vp8x := make([]byte, 10)
	vp8x[4], vp8x[5] = 0xff, 0x01 // width-1 = 511
	vp8x[7] = 0x3f                // height-1 = 63
	for name, c := range map[string]struct {
		b    []byte
		w, h int
	}{
		"lossy":    {riff("VP8 ", vp8), 300, 200},
		"lossless": {riff("VP8L", vp8l), 120, 80},
		"extended": {riff("VP8X", vp8x), 512, 64},
	} {
		w, h, err := webpSize(c.b)
		if err != nil || w != c.w || h != c.h {
			t.Errorf("%s: %dx%d %v", name, w, h, err)
		}
		if mime, err := checkLogo(c.b); err != nil || mime != "image/webp" {
			t.Errorf("%s: checkLogo %q %v", name, mime, err)
		}
	}
	if _, _, err := webpSize([]byte("RIFF\x00\x00\x00\x00WEBPVP8 short")); err == nil {
		t.Error("short header accepted")
	}
}
