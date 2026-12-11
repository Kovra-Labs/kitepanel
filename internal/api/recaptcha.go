package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
)

// recaptchaKey holds the sealed reCAPTCHA v3 settings (never returned by GET /api/settings).
const recaptchaKey = "recaptcha"

// recaptchaVerifyURL is a var so tests can stand in for Google.
var recaptchaVerifyURL = "https://www.google.com/recaptcha/api/siteverify"

var recaptchaKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{20,100}$`)

type recaptchaConfig struct {
	SiteKey  string  `json:"site_key"`
	Secret   string  `json:"secret"`
	MinScore float64 `json:"min_score"`
	Enabled  bool    `json:"enabled"`
}

func (c *recaptchaConfig) active() bool {
	return c != nil && c.Enabled && c.SiteKey != "" && c.Secret != ""
}

// recaptchaCache keeps the settings in memory: the CSP header and the login page read them on every request.
type recaptchaCache struct {
	mu   sync.Mutex
	conf *recaptchaConfig
	at   time.Time
}

const recaptchaCacheFor = 30 * time.Second // also how soon `kitepanel recaptcha-off` takes effect

func (s *Server) recaptcha(ctx context.Context) *recaptchaConfig {
	c := &s.recaptchaC
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < recaptchaCacheFor {
		return c.conf
	}
	c.conf, c.at = s.loadRecaptcha(ctx), time.Now()
	return c.conf
}

func (s *Server) forgetRecaptcha() {
	s.recaptchaC.mu.Lock()
	s.recaptchaC.at = time.Time{}
	s.recaptchaC.mu.Unlock()
}

func (s *Server) loadRecaptcha(ctx context.Context) *recaptchaConfig {
	kv, err := s.store.Settings(ctx)
	if err != nil || kv[recaptchaKey] == "" {
		return nil
	}
	plain, err := s.sealer.Open(kv[recaptchaKey])
	if err != nil {
		// For example a backup from another server: treated as off, so nobody is locked out.
		slog.Error("cannot decrypt the reCAPTCHA settings; reCAPTCHA is off")
		return nil
	}
	var c recaptchaConfig
	if json.Unmarshal([]byte(plain), &c) != nil {
		return nil
	}
	return &c
}

func (s *Server) saveRecaptcha(ctx context.Context, c *recaptchaConfig) error {
	v := ""
	if c != nil {
		b, _ := json.Marshal(c)
		v = s.sealer.Seal(string(b))
	}
	err := s.store.SetSettings(ctx, map[string]string{recaptchaKey: v})
	s.forgetRecaptcha()
	return err
}

type recaptchaResult struct {
	Success  bool     `json:"success"`
	Score    float64  `json:"score"`
	Action   string   `json:"action"`
	Hostname string   `json:"hostname"`
	Errors   []string `json:"error-codes"`
}

var errRecaptchaUnreachable = errors.New("cannot reach Google reCAPTCHA")

func recaptchaVerify(ctx context.Context, secret, token, ip string) (*recaptchaResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	form := url.Values{"secret": {secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", recaptchaVerifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errRecaptchaUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errRecaptchaUnreachable
	}
	var out recaptchaResult
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil {
		return nil, errRecaptchaUnreachable
	}
	return &out, nil
}

// requestHost is the host name the browser used, without a port.
func requestHost(r *http.Request) string {
	h := r.Host
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// recaptchaCheck verifies a token for one action on this panel's host. It returns a short reason when it fails.
func (s *Server) recaptchaCheck(r *http.Request, c *recaptchaConfig, token, action string) (float64, string) {
	if token == "" || len(token) > 4096 {
		return 0, "no token"
	}
	res, err := recaptchaVerify(r.Context(), c.Secret, token, s.clientIP(r))
	switch {
	case err != nil:
		return 0, "unreachable"
	case !res.Success:
		return 0, "rejected " + strings.Join(res.Errors, ",")
	case res.Action != action:
		return res.Score, "wrong action"
	case !strings.EqualFold(res.Hostname, requestHost(r)):
		return res.Score, "wrong host " + truncate(res.Hostname, 80)
	case res.Score < c.MinScore:
		return res.Score, "low score"
	}
	return res.Score, ""
}

// loginRecaptcha reports whether the sign-in passed reCAPTCHA. A failure is never a hard refusal:
// the image code is asked instead, so a blocked Google or a low score cannot lock anyone out.
func (s *Server) loginRecaptcha(r *http.Request, token string) bool {
	c := s.recaptcha(r.Context())
	if !c.active() {
		return true
	}
	score, why := s.recaptchaCheck(r, c, token, "login")
	if why != "" {
		slog.Info("reCAPTCHA did not pass, asking for the image code", "reason", why, "score", score, "ip", s.clientIP(r))
		return false
	}
	return true
}

// cspGoogle is added to the CSP while reCAPTCHA keys are saved (the page must load Google's script).
const cspGoogle = "https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/"

func (s *Server) csp(r *http.Request) string {
	script, frame := "'self'", "'none'"
	if c := s.recaptcha(r.Context()); c != nil && c.SiteKey != "" {
		script += " " + cspGoogle
		frame = "https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/"
	}
	return "default-src 'self'; script-src " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; frame-src " + frame + "; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}

type recaptchaView struct {
	SiteKey   string  `json:"site_key"`
	Secret    string  `json:"secret,omitempty"` // write only
	MinScore  float64 `json:"min_score"`
	Enabled   bool    `json:"enabled"`
	SecretSet bool    `json:"secret_set"`
	Token     string  `json:"token,omitempty"` // from the browser, to prove the keys work before turning on
}

var recaptchaScores = []float64{0.1, 0.3, 0.5, 0.7, 0.9}

// requireOwner limits a handler to owners: the sign-in page protection is theirs to change.
func requireOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if userFrom(r.Context()).Role != auth.RoleOwner {
			writeErr(w, 403, "only an owner can change this")
			return
		}
		next(w, r)
	}
}

func (s *Server) getRecaptcha(w http.ResponseWriter, r *http.Request) {
	v := recaptchaView{MinScore: 0.5}
	if c := s.loadRecaptcha(r.Context()); c != nil {
		v = recaptchaView{SiteKey: c.SiteKey, MinScore: c.MinScore, Enabled: c.Enabled, SecretSet: c.Secret != ""}
	}
	writeJSON(w, 200, v)
}

func (s *Server) putRecaptcha(w http.ResponseWriter, r *http.Request) {
	var in recaptchaView
	if !readJSON(w, r, &in) {
		return
	}
	old := s.loadRecaptcha(r.Context())
	c := recaptchaConfig{SiteKey: strings.TrimSpace(in.SiteKey), Secret: strings.TrimSpace(in.Secret), MinScore: in.MinScore, Enabled: in.Enabled}
	if c.Secret == "" && old != nil {
		c.Secret = old.Secret
	}
	if !recaptchaKeyRe.MatchString(c.SiteKey) || !recaptchaKeyRe.MatchString(c.Secret) {
		writeErr(w, 422, "enter the site key and the secret key from the reCAPTCHA admin console")
		return
	}
	if c.SiteKey == c.Secret {
		writeErr(w, 422, "the secret key must differ from the site key")
		return
	}
	if !slices.Contains(recaptchaScores, c.MinScore) {
		writeErr(w, 422, "invalid minimum score")
		return
	}
	keysChanged := old == nil || old.SiteKey != c.SiteKey || old.Secret != c.Secret
	var score float64
	switch {
	case keysChanged:
		// New keys: make sure this server reaches Google (it checks a made-up token before the secret,
		// so only the browser test proves the keys). Turning on waits for that test, which can only
		// load the new site key after the page reloads with the new CSP.
		res, err := recaptchaVerify(r.Context(), c.Secret, "kitepanel-key-check", "")
		if err != nil {
			writeErr(w, 422, "cannot reach Google reCAPTCHA from this server, try again later")
			return
		}
		if slices.Contains(res.Errors, "invalid-input-secret") {
			writeErr(w, 422, "Google rejected the secret key")
			return
		}
		c.Enabled = false
	case c.Enabled && !old.Enabled:
		var why string
		if score, why = s.recaptchaCheck(r, &c, in.Token, "settings"); why != "" && why != "low score" {
			slog.Info("reCAPTCHA test failed", "reason", why)
			writeErr(w, 422, "the reCAPTCHA test failed: check that this panel's domain is added to the site key, that it is a v3 key, and that the secret key belongs to it")
			return
		}
	}
	if err := s.saveRecaptcha(r.Context(), &c); err != nil {
		internalErr(w, r, err)
		return
	}
	state := "keys saved, off"
	if c.Enabled {
		state = "on"
	}
	s.audit(r, "settings.recaptcha", state)
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": c.Enabled, "keys_changed": keysChanged, "score": score})
}

func (s *Server) deleteRecaptcha(w http.ResponseWriter, r *http.Request) {
	if err := s.saveRecaptcha(r.Context(), nil); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "settings.recaptcha", "removed")
	writeJSON(w, 200, map[string]bool{"ok": true})
}
