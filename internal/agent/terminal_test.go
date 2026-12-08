package agent

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
)

func TestTerminal(t *testing.T) {
	terms := NewTerminals()
	var mu sync.Mutex
	var out strings.Builder
	done := make(chan struct{})
	session := "test-session-0123456789"
	err := terms.Open(protocol.TermOpen{Session: session, Cols: 100, Rows: 30}, func(b []byte) { mu.Lock(); out.Write(b); mu.Unlock() }, func() { close(done) })
	if err != nil {
		t.Fatal(err)
	}
	if terms.Open(protocol.TermOpen{Session: session, Cols: 80, Rows: 24}, func([]byte) {}, func() {}) == nil {
		t.Fatal("duplicate session accepted")
	}
	terms.Input(session, []byte("stty size; echo kp-$((40+2)); exit\n"))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		terms.CloseAll()
		t.Fatal("shell did not exit")
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(out.String(), "30 100") || !strings.Contains(out.String(), "kp-42") {
		t.Fatalf("unexpected output: %q", out.String())
	}
	if terms.Open(protocol.TermOpen{Session: "bad id", Cols: 80, Rows: 24}, func([]byte) {}, func() {}) == nil {
		t.Fatal("invalid session id accepted")
	}
}

func TestTerminalStartFolder(t *testing.T) {
	terms := NewTerminals()
	dir := t.TempDir()
	var mu sync.Mutex
	var out strings.Builder
	done := make(chan struct{})
	s := "test-session-folder-0123"
	if err := terms.Open(protocol.TermOpen{Session: s, Cols: 80, Rows: 24, Dir: dir}, func(b []byte) { mu.Lock(); out.Write(b); mu.Unlock() }, func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	terms.Input(s, []byte("echo at-$PWD; exit\n"))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		terms.CloseAll()
		t.Fatal("shell did not exit")
	}
	mu.Lock()
	got := out.String()
	mu.Unlock()
	if !strings.Contains(got, "at-"+dir) {
		t.Fatalf("shell did not start in %s: %q", dir, got)
	}
	for _, o := range []protocol.TermOpen{
		{Dir: "relative/x"}, {Dir: dir + "/../x"}, {Dir: dir + "/missing"},
		{RunAs: "root"}, {RunAs: "kp1; id"}, {RunAs: "www-data"},
	} {
		o.Session, o.Cols, o.Rows = "test-session-bad-0123456", 80, 24
		if terms.Open(o, func([]byte) {}, func() {}) == nil {
			t.Errorf("accepted %+v", o)
			terms.CloseAll()
		}
	}
}
