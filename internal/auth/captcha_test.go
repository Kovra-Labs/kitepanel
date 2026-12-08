package auth

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestCaptcha(t *testing.T) {
	c := NewCaptchas()
	id, img, ok := c.New()
	if !ok || !strings.HasPrefix(img, "data:image/svg+xml;base64,") {
		t.Fatal("no image")
	}
	svg, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(img, "data:image/svg+xml;base64,"))
	code := c.m[id].code
	if strings.Contains(string(svg), "<text") || code == "" {
		t.Fatal("code readable from the SVG")
	}
	if c.Verify(id, "x"+code) || c.Verify(id, code) {
		t.Fatal("a challenge must be single-use")
	}
	id, _, _ = c.New()
	if !c.Verify(id, c.m[id].code) {
		t.Fatal("right answer rejected")
	}
	if c.Verify("nope", "12345") {
		t.Fatal("unknown id accepted")
	}
}
