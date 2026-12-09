package store

import (
	"context"
	"testing"
)

// A new password is kept aside until the server confirms it; a failed change keeps the old one.
func TestDatabasePasswordPending(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	d := &Database{Engine: "mysql", Name: "shop", Username: "shop"}
	if err := st.CreateDatabase(ctx, d); err != nil {
		t.Fatal(err)
	}
	check := func(want string, has bool) {
		t.Helper()
		got, err := st.DatabasePassword(ctx, d.ID)
		if err != nil || got != want {
			t.Fatalf("password %q, %v; want %q", got, err, want)
		}
		rec, _ := st.DatabaseByID(ctx, d.ID)
		if rec.HasPassword != has {
			t.Fatalf("has_password = %v", rec.HasPassword)
		}
	}
	check("", false)
	st.SetDatabasePasswordPending(ctx, d.ID, "sealed-1")
	check("", false)
	st.SettleDatabasePassword(ctx, d.ID, true)
	check("sealed-1", true)
	st.SetDatabasePasswordPending(ctx, d.ID, "sealed-2")
	st.SettleDatabasePassword(ctx, d.ID, false)
	check("sealed-1", true)
	st.SettleDatabasePassword(ctx, d.ID, true) // nothing pending: unchanged
	check("sealed-1", true)
	if _, err := st.DatabasePassword(ctx, "00000000-0000-7000-8000-000000000000"); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
}
