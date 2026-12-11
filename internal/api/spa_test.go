package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestAcceptsEncoding(t *testing.T) {
	for _, c := range []struct {
		h, enc string
		ok     bool
	}{
		{"gzip, deflate, br", "br", true},
		{"gzip, deflate, br", "gzip", true},
		{"GZIP", "gzip", true},
		{"br;q=0, gzip", "br", false},
		{"br; q=0.000", "br", false},
		{"br;q=0.5", "br", true},
		{"br;q=nonsense", "br", false},
		{"", "br", false},
		{"brotli", "br", false},
	} {
		if got := acceptsEncoding(c.h, c.enc); got != c.ok {
			t.Errorf("%q %s = %v", c.h, c.enc, got)
		}
	}
}

func TestSPAServesPrecompressedAssets(t *testing.T) {
	s := &Server{web: fstest.MapFS{
		"index.html":       {Data: []byte("<html>")},
		"index.html.br":    {Data: []byte("BR-INDEX")},
		"assets/app.js":    {Data: []byte("plain js")},
		"assets/app.js.br": {Data: []byte("BR-JS")},
		"assets/app.js.gz": {Data: []byte("GZ-JS")},
		"assets/small.css": {Data: []byte("a{}")},
	}}
	get := func(p, ae string, extra ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", p, nil)
		r.Header.Set("Accept-Encoding", ae)
		if len(extra) == 2 {
			r.Header.Set(extra[0], extra[1])
		}
		w := httptest.NewRecorder()
		s.spa().ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct{ path, ae, body, enc, ct string }{
		{"/assets/app.js", "gzip, br", "BR-JS", "br", "text/javascript"},
		{"/assets/app.js", "gzip", "GZ-JS", "gzip", "text/javascript"},
		{"/assets/app.js", "br;q=0, identity", "plain js", "", "text/javascript"},
		{"/assets/small.css", "br", "a{}", "", "text/css"},
		{"/sites/42", "br", "BR-INDEX", "br", "text/html"}, // client-side route
	} {
		w := get(c.path, c.ae)
		if w.Code != 200 || w.Body.String() != c.body || w.Header().Get("Content-Encoding") != c.enc {
			t.Errorf("%s [%s]: %d %q enc=%q", c.path, c.ae, w.Code, w.Body.String(), w.Header().Get("Content-Encoding"))
		}
		if ct := w.Header().Get("Content-Type"); len(ct) < len(c.ct) || ct[:len(c.ct)] != c.ct {
			t.Errorf("%s: content type %q", c.path, ct)
		}
		if w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s: no Vary header", c.path)
		}
	}
	// A range request gets the whole compressed file, never a slice of it.
	if w := get("/assets/app.js", "br", "Range", "bytes=0-1"); w.Code != http.StatusOK || w.Body.String() != "BR-JS" {
		t.Errorf("range: %d %q", w.Code, w.Body.String())
	}
}
