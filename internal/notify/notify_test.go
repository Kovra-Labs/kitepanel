package notify

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var msg = Message{Title: "CPU high", Text: "CPU at 95% for 5 minutes", Level: "warning", Event: "cpu", Host: "web1", Time: time.Unix(1700000000, 0)}

func TestValidate(t *testing.T) {
	ok := []struct {
		kind string
		c    Config
	}{
		{KindEmail, Config{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLS: "starttls", From: "panel@example.com", To: "a@example.com, b@example.com"}},
		{KindTelegram, Config{BotToken: "123456:ABCdefGhIJKlmnOPQrstUVwxyz012345", ChatID: "-1001234"}},
		{KindWebhook, Config{URL: "https://hooks.example.com/x"}},
	}
	for _, x := range ok {
		if err := Validate(x.kind, x.c); err != nil {
			t.Errorf("%s: %v", x.kind, err)
		}
	}
	bad := []struct {
		kind string
		c    Config
	}{
		{KindEmail, Config{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLS: "starttls", From: "panel@example.com", To: "a@example.com\r\nBcc: x@evil"}},
		{KindEmail, Config{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLS: "starttls", From: "a@x.com,b@x.com", To: "a@example.com"}},
		{KindEmail, Config{SMTPHost: "bad host", SMTPPort: 587, SMTPTLS: "starttls", From: "a@x.com", To: "a@example.com"}},
		{KindTelegram, Config{BotToken: "../../x", ChatID: "1"}},
		{KindWebhook, Config{URL: "file:///etc/passwd"}},
		{KindWebhook, Config{URL: "https://user:pw@example.com/"}},
		{"sms", Config{}},
	}
	for _, x := range bad {
		if Validate(x.kind, x.c) == nil {
			t.Errorf("%s accepted: %+v", x.kind, x.c)
		}
	}
}

func TestWebhookRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	err := Send(context.Background(), KindWebhook, Config{URL: srv.URL}, msg)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback webhook not refused: %v", err)
	}
}

func TestWebhookAndTelegram(t *testing.T) {
	AllowPrivate = true
	defer func() { AllowPrivate = false }()
	var got map[string]any
	var secret, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, secret = r.URL.Path, r.Header.Get("X-KitePanel-Secret")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
	}))
	defer srv.Close()
	if err := Send(context.Background(), KindWebhook, Config{URL: srv.URL + "/hook", Secret: "s3"}, msg); err != nil {
		t.Fatal(err)
	}
	if secret != "s3" || got["event"] != "cpu" || !strings.Contains(got["content"].(string), "[WARNING] web1: CPU high") {
		t.Fatalf("webhook payload: %v %q", got, secret)
	}
	telegramAPI = srv.URL
	defer func() { telegramAPI = "https://api.telegram.org" }()
	token := "123456:ABCdefGhIJKlmnOPQrstUVwxyz012345"
	if err := Send(context.Background(), KindTelegram, Config{BotToken: token, ChatID: "42"}, msg); err != nil {
		t.Fatal(err)
	}
	if path != "/bot"+token+"/sendMessage" || got["chat_id"] != "42" {
		t.Fatalf("telegram: %s %v", path, got)
	}
}

func TestErrorsNeverShowTheBotToken(t *testing.T) {
	telegramAPI = "https://127.0.0.1:1"
	defer func() { telegramAPI = "https://api.telegram.org" }()
	token := "123456:ABCdefGhIJKlmnOPQrstUVwxyz012345"
	err := Send(context.Background(), KindTelegram, Config{BotToken: token, ChatID: "42"}, msg)
	if err == nil || strings.Contains(err.Error(), "ABCdef") {
		t.Fatalf("error leaks token or nil: %v", err)
	}
}

// A minimal SMTP server without auth or TLS.
func TestEmail(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	data := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		rd := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 test")
		var body strings.Builder
		inData := false
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					data <- body.String()
					say("250 ok")
					continue
				}
				body.WriteString(line)
				continue
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				say("250 test")
			case cmd == "DATA":
				inData = true
				say("354 go")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	c := Config{SMTPHost: "127.0.0.1", SMTPPort: port, SMTPTLS: "none", From: "panel@example.com", To: "ops@example.com"}
	if err := Send(context.Background(), KindEmail, c, msg); err != nil {
		t.Fatal(err)
	}
	got := <-data
	if !strings.Contains(got, "Subject: [WARNING] web1: CPU high") || !strings.Contains(got, "CPU at 95%") {
		t.Fatalf("mail: %q", got)
	}
}
