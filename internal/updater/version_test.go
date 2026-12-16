package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The signature covers the version, so an old signed release cannot be passed off as a new one.
func TestSignedVersionMustMatch(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := PublicKey
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	defer func() { PublicKey = old }()

	for _, tc := range []struct {
		name, inside string // inside: the VERSION file, "" = none
		ok           bool
	}{
		{"same version", "2.0.0\n", true},
		{"older release under a new tag", "1.0.0\n", false},
		{"no version", "", false},
	} {
		var tgz bytes.Buffer
		gz := gzip.NewWriter(&tgz)
		tw := tar.NewWriter(gz)
		files := [][2]string{{"kitepanel", "new program"}}
		if tc.inside != "" {
			files = append([][2]string{{"VERSION", tc.inside}}, files...)
		}
		for _, f := range files {
			tw.WriteHeader(&tar.Header{Name: f[0], Mode: 0o755, Size: int64(len(f[1])), Typeflag: tar.TypeReg})
			tw.Write([]byte(f[1]))
		}
		tw.Close()
		gz.Close()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".sig") {
				w.Write([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, tgz.Bytes()))))
				return
			}
			w.Write(tgz.Bytes())
		}))
		bin := filepath.Join(t.TempDir(), "kitepanel")
		os.WriteFile(bin, []byte("running program"), 0o755)
		u := New("x/y", "1.5.0")
		u.BinPath = bin
		err := u.Apply(t.Context(), &Release{Version: "2.0.0", assetURL: srv.URL + "/a", sigURL: srv.URL + "/a.sig"})
		srv.Close()
		got, _ := os.ReadFile(bin)
		if (err == nil) != tc.ok || (string(got) == "new program") != tc.ok {
			t.Errorf("%s: err %v, program %q", tc.name, err, got)
		}
	}
}
