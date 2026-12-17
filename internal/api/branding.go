package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // registers JPEG for image.DecodeConfig
	_ "image/png"  // registers PNG for image.DecodeConfig
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Panel name and logo, chosen in Settings → Branding.
const (
	defaultPanelName = "KitePanel"
	maxPanelName     = 40 // characters
	// logoKey holds "<mime>;<base64>" in the settings table; never returned by GET /api/settings.
	logoKey      = "logo"
	maxLogoBytes = 512 << 10
	minLogoSide  = 16
	maxLogoSide  = 2048
)

// SVG is refused on purpose: it can carry scripts.
var logoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

// validPanelName allows printable text without < or >; "" restores the default name.
func validPanelName(v string) bool {
	// No < or >: the name is escaped wherever it is shown, this guards any future HTML use.
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxPanelName || strings.ContainsAny(v, "<>") {
		return false
	}
	for _, r := range v {
		// Cf covers invisible and right-to-left override characters that could disguise the name.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}

// panelName is the name shown in the panel, on the sign-in page and in authenticator apps.
func (s *Server) panelName() string {
	if v := s.settings.Get("panel_name"); v != "" {
		return v
	}
	return defaultPanelName
}

type logoImage struct {
	mime string
	data []byte
	etag string // "" = no custom logo
}

// logoCache keeps the logo in memory: every page load asks for it.
type logoCache struct {
	mu     sync.Mutex
	loaded bool
	img    logoImage
}

func (s *Server) logo(ctx context.Context) logoImage {
	c := &s.logoC
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded {
		return c.img
	}
	kv, err := s.store.Settings(ctx)
	if err != nil {
		slog.Error("load logo", "err", err)
		return logoImage{} // try again on the next request
	}
	c.img, c.loaded = decodeLogo(kv[logoKey]), true
	return c.img
}

func (s *Server) forgetLogo() {
	s.logoC.mu.Lock()
	s.logoC.loaded = false
	s.logoC.mu.Unlock()
}

func encodeLogo(mime string, data []byte) string {
	return mime + ";" + base64.StdEncoding.EncodeToString(data)
}

func decodeLogo(v string) logoImage {
	mime, b64, ok := strings.Cut(v, ";")
	if !ok || !logoTypes[mime] {
		return logoImage{}
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) == 0 {
		return logoImage{}
	}
	sum := sha256.Sum256(data)
	return logoImage{mime: mime, data: data, etag: hex.EncodeToString(sum[:8])}
}

var errLogoType = errors.New("use a PNG, JPEG or WebP image")

// checkLogo returns the image type after checking the bytes and the size in pixels.
func checkLogo(b []byte) (string, error) {
	mime := http.DetectContentType(b)
	var w, h int
	switch mime {
	case "image/png", "image/jpeg":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return "", errLogoType
		}
		w, h = cfg.Width, cfg.Height
	case "image/webp":
		var err error
		if w, h, err = webpSize(b); err != nil {
			return "", err
		}
	default:
		return "", errLogoType
	}
	if w < minLogoSide || h < minLogoSide || w > maxLogoSide || h > maxLogoSide {
		return "", errors.New("the logo must be between 16 and 2048 pixels wide and high")
	}
	return mime, nil
}

// webpSize reads the canvas size from a WebP header: lossy (VP8), lossless (VP8L) or extended (VP8X).
func webpSize(b []byte) (int, int, error) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, errLogoType
	}
	switch string(b[12:16]) {
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, errLogoType
		}
		return int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff), nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, errLogoType
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, nil
	case "VP8X":
		return 1 + (int(b[24]) | int(b[25])<<8 | int(b[26])<<16), 1 + (int(b[27]) | int(b[28])<<8 | int(b[29])<<16), nil
	}
	return 0, 0, errLogoType
}

// getLogo is public: the sign-in page shows the logo too.
func (s *Server) getLogo(w http.ResponseWriter, r *http.Request) {
	img := s.logo(r.Context())
	if img.etag == "" {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.mime)
	h.Set("ETag", `"`+img.etag+`"`)
	// The page asks for /api/settings/logo?v=<etag>: a new logo gets a new address.
	if r.URL.Query().Get("v") == img.etag {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	if r.Header.Get("If-None-Match") == `"`+img.etag+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(img.data)
}

func (s *Server) putLogo(w http.ResponseWriter, r *http.Request) {
	// Not a type a plain HTML form can send: one more guard against cross-site requests.
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		writeErr(w, 415, "content type must be application/octet-stream")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLogoBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, 413, "the logo must be 512 KB or smaller")
			return
		}
		writeErr(w, 400, "invalid request body")
		return
	}
	mime, err := checkLogo(data)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if err := s.store.SetSettings(r.Context(), map[string]string{logoKey: encodeLogo(mime, data)}); err != nil {
		internalErr(w, r, err)
		return
	}
	s.forgetLogo()
	s.audit(r, "settings.logo_updated", mime)
	writeJSON(w, 200, map[string]string{"logo": s.logo(r.Context()).etag})
}

func (s *Server) deleteLogo(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSettings(r.Context(), map[string]string{logoKey: ""}); err != nil {
		internalErr(w, r, err)
		return
	}
	s.forgetLogo()
	s.audit(r, "settings.logo_removed", "")
	writeJSON(w, 200, map[string]string{"logo": ""})
}

// totpIssuer is the panel name for authenticator apps: ":" would split their label.
func (s *Server) totpIssuer() string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s.panelName(), ":", " ")), " ")
}
