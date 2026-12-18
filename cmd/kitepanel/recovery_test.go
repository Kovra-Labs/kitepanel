package main

import (
	"context"
	"testing"

	"github.com/kitepanel/kitepanel/internal/store"
)

func recoveryStore(t *testing.T) (string, *store.User) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	u := &store.User{Username: "alice", PasswordHash: "x", Role: "admin"}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTOTP(ctx, u.ID, "sealed", true); err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := st.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSettings(ctx, map[string]string{"entry_path": "secretpath1", "ip_whitelist": "203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	return dir, u
}

func reopen(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestRecoveryCommands(t *testing.T) {
	dir, _ := recoveryStore(t)
	data := []string{"-data", dir}
	ctx := context.Background()

	if err := panelInfo(data); err != nil {
		t.Fatal(err)
	}
	if err := ipAllowOff(data); err != nil {
		t.Fatal(err)
	}
	if err := twoFAOff(append([]string{"alice"}, data...)); err != nil {
		t.Fatal(err)
	}
	if err := enableUser(append([]string{"alice"}, data...)); err != nil {
		t.Fatal(err)
	}
	if err := entrance(append([]string{"new"}, data...)); err != nil {
		t.Fatal(err)
	}
	st := reopen(t, dir)
	kv, _ := st.Settings(ctx)
	if kv["ip_whitelist"] != "" {
		t.Fatalf("allow-list kept: %q", kv["ip_whitelist"])
	}
	if e := kv["entry_path"]; e == "secretpath1" || !entryOK(e) {
		t.Fatalf("entrance not renewed: %q", e)
	}
	u, _ := st.UserByName(ctx, "alice")
	if u.TOTPEnabled || u.TOTPSecret != "" || u.Disabled {
		t.Fatalf("user not recovered: %+v", u)
	}
	st.Close()

	if err := entrance(append([]string{"off"}, data...)); err != nil {
		t.Fatal(err)
	}
	if kv, _ := reopen(t, dir).Settings(ctx); kv["entry_path"] != "" {
		t.Fatalf("entrance kept: %q", kv["entry_path"])
	}
}

func entryOK(e string) bool {
	if len(e) != 10 {
		return false
	}
	for _, c := range e {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func TestRecoveryUsage(t *testing.T) {
	dir := t.TempDir()
	for name, err := range map[string]error{
		"2fa-off no user":     twoFAOff([]string{"-data", dir}),
		"enable-user no user": enableUser(nil),
		"2fa-off unknown":     twoFAOff([]string{"bob", "-data", dir}),
		"entrance bad action": entrance([]string{"set", "-data", dir}),
	} {
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
