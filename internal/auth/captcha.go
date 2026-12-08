package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

// Captchas hands out single-use 5-digit image challenges for the login page.
type Captchas struct {
	mu sync.Mutex
	m  map[string]captcha
}

type captcha struct {
	code string
	exp  time.Time
}

const (
	captchaTTL = 5 * time.Minute
	captchaMax = 20000
)

func NewCaptchas() *Captchas { return &Captchas{m: map[string]captcha{}} }

func rnd(n int64) int64 {
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		panic(err)
	}
	return v.Int64()
}

// New returns a challenge id and its image as an SVG data URL.
func (c *Captchas) New() (id, image string, ok bool) {
	code := fmt.Sprintf("%05d", rnd(100000))
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id = hex.EncodeToString(b)
	now := time.Now()
	c.mu.Lock()
	if len(c.m) >= captchaMax {
		for k, v := range c.m {
			if now.After(v.exp) {
				delete(c.m, k)
			}
		}
	}
	if len(c.m) >= captchaMax {
		c.mu.Unlock()
		return "", "", false
	}
	c.m[id] = captcha{code: code, exp: now.Add(captchaTTL)}
	c.mu.Unlock()
	return id, "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(renderCaptcha(code))), true
}

// Verify consumes the challenge whatever the answer, so each image can be tried once.
func (c *Captchas) Verify(id, answer string) bool {
	c.mu.Lock()
	v, found := c.m[id]
	delete(c.m, id)
	c.mu.Unlock()
	answer = strings.TrimSpace(answer)
	return found && time.Now().Before(v.exp) && len(answer) == len(v.code) &&
		subtle.ConstantTimeCompare([]byte(answer), []byte(v.code)) == 1
}

// Seven-segment strokes per digit (a b c d e f g), drawn as jittered paths, never as text.
var segs = [10]string{"abcdef", "bc", "abged", "abgcd", "fgbc", "afgcd", "afgedc", "abc", "abcdefg", "abcdfg"}

func renderCaptcha(code string) string {
	const w, h = 150, 50
	j := func(v float64) float64 { return v + float64(rnd(5)-2) }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d"><rect width="100%%" height="100%%" fill="#f1f1f8"/>`, w, h, w, h)
	for i := 0; i < 6; i++ { // noise lines
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#%02x%02x%02x" stroke-width="1"/>`, rnd(w), rnd(h), rnd(w), rnd(h), 120+rnd(100), 120+rnd(100), 150+rnd(100))
	}
	for i, ch := range code {
		x0 := 12 + float64(i)*26 + float64(rnd(5))
		y0 := 10 + float64(rnd(6))
		sw, sh := 14.0, 14.0
		pts := map[byte][4]float64{
			'a': {0, 0, sw, 0}, 'b': {sw, 0, sw, sh}, 'c': {sw, sh, sw, 2 * sh}, 'd': {0, 2 * sh, sw, 2 * sh},
			'e': {0, sh, 0, 2 * sh}, 'f': {0, 0, 0, sh}, 'g': {0, sh, sw, sh},
		}
		skew := float64(rnd(7) - 3)
		fmt.Fprintf(&b, `<g transform="translate(%.1f %.1f) skewX(%.0f)" stroke="#%02x%02x%02x" stroke-width="3" stroke-linecap="round" fill="none">`,
			x0, y0, skew*4, 30+rnd(60), 30+rnd(50), 90+rnd(80))
		for _, s := range []byte(segs[ch-'0']) {
			p := pts[s]
			fmt.Fprintf(&b, `<path d="M%.1f %.1fL%.1f %.1f"/>`, j(p[0]), j(p[1]), j(p[2]), j(p[3]))
		}
		b.WriteString(`</g>`)
	}
	for i := 0; i < 25; i++ { // speckles
		fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="1" fill="#9a9bb8"/>`, rnd(w), rnd(h))
	}
	b.WriteString(`</svg>`)
	return b.String()
}
