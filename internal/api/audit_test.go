package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Two owners demoting or deleting each other at the same moment must leave one owner.
func TestOwnersCannotRemoveEachOther(t *testing.T) {
	for _, method := range []string{"PUT", "DELETE"} {
		for round := range 10 {
			p := newTestPanel(t, auth.RoleOwner)
			ctx := context.Background()
			hash, _ := auth.HashPassword(p.pw)
			bob := &store.User{Username: "bob", PasswordHash: hash, Role: auth.RoleOwner}
			if err := p.st.CreateUser(ctx, bob); err != nil {
				t.Fatal(err)
			}
			p.login("")
			q := &testPanel{t: t, s: p.s, st: p.st, h: p.h, u: bob, pw: p.pw}
			q.login("")
			start := make(chan struct{})
			var wg sync.WaitGroup
			for _, x := range []struct {
				by     *testPanel
				target string
			}{{p, bob.ID}, {q, p.u.ID}} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					var body any
					if method == "PUT" {
						body = map[string]any{"role": auth.RoleViewer}
					}
					x.by.do(method, "/api/users/"+x.target, body)
				}()
			}
			close(start)
			wg.Wait()
			users, _ := p.st.ListUsers(ctx)
			owners := 0
			for _, u := range users {
				if u.Role == auth.RoleOwner && !u.Disabled {
					owners++
				}
			}
			if owners != 1 {
				t.Fatalf("%s round %d: %d owners left, want 1", method, round, owners)
			}
		}
	}
}

// A second click while the first repair is still checking the panel must not start another one.
func TestRepairStartsOnce(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	p.s.repair.op.Lock() // holds the first request between its checks and its saved report
	first := make(chan int)
	go func() {
		w, _ := p.do("POST", "/api/repair", map[string]any{})
		first <- w.Code
	}()
	second := 0
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p.s.repair.run.TryLock() {
			p.s.repair.run.Unlock()
			time.Sleep(5 * time.Millisecond)
			continue
		}
		r := httptest.NewRequest("POST", "/api/repair", strings.NewReader("{}"))
		r.RemoteAddr = "203.0.113.7:5000"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", p.csr)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: p.tok})
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			p.h.ServeHTTP(w, r)
			done <- w.Code
		}()
		select {
		case second = <-done:
		case <-time.After(3 * time.Second): // it waits to start a second repair
		}
		break
	}
	p.s.repair.op.Unlock()
	if code := <-first; code != 202 {
		t.Fatalf("first: %d", code)
	}
	if second != 409 {
		t.Fatalf("second: %d", second)
	}
}

// Past the cap on stored details, the one-hour view still counts every block.
func TestWAFHourStatsPastTheCap(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	now := time.Now().Unix()
	ev := make([]store.WAFEvent, store.WAFKeepEvents+500)
	for i := range ev {
		ev[i] = store.WAFEvent{Time: now, IP: "198.51.100.1", Rule: "sqli", Country: "DE", Hits: 1}
	}
	if err := p.st.SaveWAFChunk(ctx, "a.test", "waf", store.WAFChunk{Events: ev}, nil); err != nil {
		t.Fatal(err)
	}
	out, err := p.s.computeWAFStats(ctx, []string{"a.test"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out.Blocked != len(ev) || len(out.Rules) != 1 || out.Rules[0].Count != len(ev) || out.IPs[0].Count != len(ev) {
		t.Fatalf("blocked %d, rules %+v, ips %+v; want %d", out.Blocked, out.Rules, out.IPs, len(ev))
	}
}

// When the agent is lost during a create, the login or database may exist: its record stays.
func TestLostCreateKeepsRecord(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	x := newTestSite(t, p)
	for _, tc := range []struct {
		res  protocol.JobResult
		want string // "" = the record is gone
	}{
		{protocol.JobResult{Error: "agent disconnected", Lost: true}, "error"},
		{protocol.JobResult{Error: "useradd failed"}, ""},
		{protocol.JobResult{OK: true}, "active"},
	} {
		d := &store.Database{Engine: "mysql", Name: "shop", Username: "shop"}
		if err := p.st.CreateDatabase(ctx, d); err != nil {
			t.Fatal(err)
		}
		f := &store.FTPAccount{SiteID: x.ID, Username: "shop_ftp", SFTP: true}
		if err := p.st.CreateFTP(ctx, f); err != nil {
			t.Fatal(err)
		}
		p.s.onJobDone(ctx, &store.Job{Action: spec.ActionDBCreate, Params: `{"id":"` + d.ID + `"}`}, tc.res)
		p.s.onJobDone(ctx, &store.Job{Action: spec.ActionFTP, Params: `{"id":"` + f.ID + `"}`}, tc.res)
		db, ftp := "", ""
		if got, err := p.st.DatabaseByID(ctx, d.ID); err == nil {
			db = got.Status
		}
		if got, err := p.st.FTPByID(ctx, f.ID); err == nil {
			ftp = got.Status
		}
		if db != tc.want || ftp != tc.want {
			t.Errorf("%+v: database %q, ftp %q, want %q", tc.res, db, ftp, tc.want)
		}
		_ = p.st.DeleteDatabase(ctx, d.ID)
		_ = p.st.DeleteFTP(ctx, f.ID)
	}
}

// Moving 2FA to a new phone within one time step: the old code must not block the new secret's.
func TestNew2FASecretInTheSameStep(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	secret, _ := enableTOTP(t, p)
	// The next step's code is accepted too (clock drift) and is the last one used.
	if w, _ := p.do("POST", "/api/auth/2fa/disable", map[string]string{"password": p.pw, "code": auth.TOTPCode(secret, time.Now().Add(30*time.Second))}); w.Code != 200 {
		t.Fatalf("disable: %d %s", w.Code, w.Body)
	}
	enableTOTP(t, p)
}
