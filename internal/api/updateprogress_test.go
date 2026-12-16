package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/store"
	"github.com/kitepanel/kitepanel/internal/updater"
)

// The update dialog draws its progress bar from "update.step": every stage must arrive, in order.
func TestApplyUpdateReportsSteps(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := updater.PublicKey
	updater.PublicKey = base64.StdEncoding.EncodeToString(pub)
	defer func() { updater.PublicKey = old }()

	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	bin := []byte("#!new kitepanel")
	tw.WriteHeader(&tar.Header{Name: "VERSION", Mode: 0o644, Size: 6, Typeflag: tar.TypeReg})
	tw.Write([]byte("9.9.9\n"))
	tw.WriteHeader(&tar.Header{Name: "kitepanel", Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg})
	tw.Write(bin)
	tw.Close()
	gz.Close()
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, tgz.Bytes()))

	asset := "kitepanel_linux_" + runtime.GOARCH + ".tar.gz"
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/asset"):
			w.Write(tgz.Bytes())
		case strings.HasSuffix(r.URL.Path, "/sig"):
			w.Write([]byte(sig))
		default:
			w.Write([]byte(`[{"tag_name":"v9.9.9","body":"x","assets":[{"name":"` + asset + `","browser_download_url":"` + gh.URL + `/asset"},{"name":"` + asset + `.sig","browser_download_url":"` + gh.URL + `/sig"}]}]`))
		}
	}))
	defer gh.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	binPath := filepath.Join(t.TempDir(), "kitepanel")
	os.WriteFile(binPath, []byte("#!old"), 0o755)
	up := updater.New("o/r", "9.9.8")
	up.APIBase, up.BinPath = gh.URL, binPath
	h := hub.New(st)
	s := &Server{cfg: &config.Config{UpdateRepo: "o/r"}, store: st, hub: h, updater: up, version: "9.9.8", settings: newSettingsCache(st)}
	browser := &hub.Client{All: true, Send: make(chan []byte, 512)}
	h.AddClient(browser)

	r := httptest.NewRequest("POST", "/api/system/update", nil)
	r = r.WithContext(context.WithValue(r.Context(), ctxUser, &store.User{ID: "u1", Username: "owner"}))
	w := httptest.NewRecorder()
	s.applyUpdate(w, r) // no agent enrolled: the panel updates and asks for a manual agent update
	if w.Code != 200 {
		t.Fatalf("HTTP %d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(binPath); !bytes.Equal(b, bin) {
		t.Fatal("binary not replaced")
	}

	var steps []string
	pcts := []int{}
	for len(browser.Send) > 0 {
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Step string `json:"step"`
				Pct  int    `json:"pct"`
			} `json:"data"`
		}
		json.Unmarshal(<-browser.Send, &ev)
		if ev.Type != "update.step" {
			continue
		}
		if len(steps) == 0 || steps[len(steps)-1] != ev.Data.Step {
			steps = append(steps, ev.Data.Step)
		}
		if ev.Data.Step == "download" {
			pcts = append(pcts, ev.Data.Pct)
		}
	}
	if want := []string{"check", "agent", "download", "install", "restart"}; !slices.Equal(steps, want) {
		t.Fatalf("steps %v, want %v", steps, want)
	}
	if pcts[len(pcts)-1] != 100 || !slices.IsSorted(pcts) {
		t.Fatalf("download progress %v", pcts)
	}
}
