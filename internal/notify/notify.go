// Package notify delivers alert messages to email (SMTP), Telegram and webhooks.
package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	KindEmail    = "email"
	KindTelegram = "telegram"
	KindWebhook  = "webhook"
)

// Message is one notification.
type Message struct {
	Title string    `json:"title"`
	Text  string    `json:"text"`
	Level string    `json:"level"` // info | warning | critical | resolved
	Event string    `json:"event"` // rule kind, e.g. "cpu", "ssl", "service"
	Host  string    `json:"host"`
	Time  time.Time `json:"time"`
}

// Config holds every channel kind's settings; only the fields of Kind are used.
type Config struct {
	// Email
	SMTPHost string `json:"smtp_host,omitempty"`
	SMTPPort int    `json:"smtp_port,omitempty"`
	SMTPUser string `json:"smtp_user,omitempty"`
	SMTPPass string `json:"smtp_pass,omitempty"`
	SMTPTLS  string `json:"smtp_tls,omitempty"` // starttls | tls | none
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"` // comma-separated
	// Telegram
	BotToken string `json:"bot_token,omitempty"`
	ChatID   string `json:"chat_id,omitempty"`
	// Webhook
	URL    string `json:"url,omitempty"`
	Secret string `json:"secret,omitempty"` // sent as X-KitePanel-Secret
}

// Secrets lists the fields never sent back to the browser.
var Secrets = []string{"smtp_pass", "bot_token", "secret"}

var (
	hostRe   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)
	tokenRe  = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,80}$`)
	chatIDRe = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,64})$`)
)

func validEmails(list string) bool {
	n := 0
	for _, a := range strings.Split(list, ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if e, err := mail.ParseAddress(a); err != nil || e.Address != a || strings.ContainsAny(a, "\r\n") {
			return false
		}
		n++
	}
	return n > 0 && n <= 20
}

// Validate checks a channel config for its kind.
func Validate(kind string, c Config) error {
	switch kind {
	case KindEmail:
		if !hostRe.MatchString(c.SMTPHost) {
			return errors.New("invalid SMTP host")
		}
		if c.SMTPPort < 1 || c.SMTPPort > 65535 {
			return errors.New("invalid SMTP port")
		}
		if c.SMTPTLS != "starttls" && c.SMTPTLS != "tls" && c.SMTPTLS != "none" {
			return errors.New("invalid SMTP encryption")
		}
		if len(c.SMTPUser) > 255 || len(c.SMTPPass) > 255 || strings.ContainsAny(c.SMTPUser+c.SMTPPass, "\r\n") {
			return errors.New("invalid SMTP login")
		}
		if !validEmails(c.From) || strings.Contains(c.From, ",") {
			return errors.New("invalid sender address")
		}
		if !validEmails(c.To) {
			return errors.New("invalid recipient addresses")
		}
	case KindTelegram:
		if !tokenRe.MatchString(c.BotToken) {
			return errors.New("invalid bot token")
		}
		if !chatIDRe.MatchString(c.ChatID) {
			return errors.New("invalid chat id")
		}
	case KindWebhook:
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(c.URL) > 2000 {
			return errors.New("invalid webhook URL")
		}
		if len(c.Secret) > 200 || strings.ContainsAny(c.Secret, "\r\n") {
			return errors.New("invalid webhook secret")
		}
	default:
		return errors.New("unknown channel type")
	}
	return nil
}

// Send delivers m through one channel.
func Send(ctx context.Context, kind string, c Config, m Message) error {
	if err := Validate(kind, c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch kind {
	case KindEmail:
		return sendEmail(ctx, c, m)
	case KindTelegram:
		return sendTelegram(ctx, c, m)
	default:
		return sendWebhook(ctx, c, m)
	}
}

func subject(m Message) string {
	tag := map[string]string{"critical": "CRITICAL", "warning": "WARNING", "resolved": "RESOLVED"}[m.Level]
	if tag == "" {
		tag = "INFO"
	}
	return fmt.Sprintf("[%s] %s: %s", tag, m.Host, m.Title)
}

func body(m Message) string {
	return m.Text + "\n\n" + m.Host + " · " + m.Time.Format("2006-01-02 15:04:05 MST")
}

// clean drops header-breaking characters.
func clean(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

func sendEmail(ctx context.Context, c Config, m Message) error {
	addr := net.JoinHostPort(c.SMTPHost, strconv.Itoa(c.SMTPPort))
	d := &net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	tlsCfg := &tls.Config{ServerName: c.SMTPHost, MinVersion: tls.VersionTLS12}
	if c.SMTPTLS == "tls" {
		conn, err = (&tls.Dialer{NetDialer: d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	cl, err := smtp.NewClient(conn, c.SMTPHost)
	if err != nil {
		conn.Close()
		return fmt.Errorf("SMTP greeting: %w", err)
	}
	defer cl.Close()
	if c.SMTPTLS == "starttls" {
		if err := cl.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if c.SMTPUser != "" {
		// PlainAuth refuses to send the password without TLS (except to localhost).
		if err := cl.Auth(smtp.PlainAuth("", c.SMTPUser, c.SMTPPass, c.SMTPHost)); err != nil {
			return fmt.Errorf("SMTP login: %w", err)
		}
	}
	if err := cl.Mail(c.From); err != nil {
		return fmt.Errorf("SMTP sender: %w", err)
	}
	var to []string
	for _, a := range strings.Split(c.To, ",") {
		if a = strings.TrimSpace(a); a != "" {
			if err := cl.Rcpt(a); err != nil {
				return fmt.Errorf("SMTP recipient: %w", err)
			}
			to = append(to, a)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n",
		c.From, strings.Join(to, ", "), mimeHeader(clean(subject(m))), m.Time.Format(time.RFC1123Z))
	b.WriteString(strings.ReplaceAll(body(m), "\n", "\r\n"))
	b.WriteString("\r\n")
	if _, err := w.Write(b.Bytes()); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func mimeHeader(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?utf-8?B?" + b64(s) + "?="
		}
	}
	return s
}

// telegramAPI is replaced in tests.
var telegramAPI = "https://api.telegram.org"

func sendTelegram(ctx context.Context, c Config, m Message) error {
	payload, _ := json.Marshal(map[string]any{"chat_id": c.ChatID, "text": subject(m) + "\n\n" + body(m), "disable_web_page_preview": true})
	return post(ctx, publicClient(), telegramAPI+"/bot"+c.BotToken+"/sendMessage", payload, nil, "Telegram")
}

func sendWebhook(ctx context.Context, c Config, m Message) error {
	text := subject(m) + "\n" + m.Text
	// "text" (Slack, Mattermost) and "content" (Discord) make common chat webhooks work as is.
	payload, _ := json.Marshal(map[string]any{"text": text, "content": text, "title": m.Title, "message": m.Text,
		"level": m.Level, "event": m.Event, "host": m.Host, "time": m.Time.Unix()})
	h := map[string]string{}
	if c.Secret != "" {
		h["X-KitePanel-Secret"] = c.Secret
	}
	return post(ctx, publicClient(), c.URL, payload, h, "webhook")
}

func post(ctx context.Context, cl *http.Client, u string, payload []byte, headers map[string]string, what string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "KitePanel-Notify/1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := cl.Do(req)
	if err != nil {
		// Never echo the URL: a Telegram URL contains the bot token.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("%s answered %d", what, res.StatusCode)
	}
	return nil
}

// AllowPrivate lets tests reach local servers.
var AllowPrivate = false

// publicClient refuses loopback (the panel's own host), link-local (cloud metadata), multicast and
// unspecified addresses, checked on the address actually dialled so DNS tricks cannot redirect it.
// Private networks stay allowed for self-hosted receivers (ntfy, Gotify, n8n…).
func publicClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || (!AllowPrivate && (ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast())) {
			return errors.New("address not allowed")
		}
		return nil
	}}
	tr := &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, Proxy: nil}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
