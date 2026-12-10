package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Only this website's databases, or unassigned ones for admins, may be deleted with it.
func TestSiteDeleteDBs(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	s := &Server{cfg: &config.Config{}, store: st, hub: hub.New(st)}
	a, b := &store.Site{Domain: "a.test", Type: "static"}, &store.Site{Domain: "b.test", Type: "static"}
	for _, x := range []*store.Site{a, b} {
		if err := st.CreateSite(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name string, site *string) string {
		d := &store.Database{Engine: "mysql", Name: name, Username: name, SiteID: site}
		if err := st.CreateDatabase(ctx, d); err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	own, other, free := mk("own", &a.ID), mk("other", &b.ID), mk("free", nil)
	call := func(role, ids string) ([]string, int) {
		r := httptest.NewRequest("DELETE", "/api/sites/"+a.ID+"?delete_db_ids="+ids, nil)
		r = r.WithContext(context.WithValue(r.Context(), ctxUser, &store.User{ID: "u", Role: role}))
		got, code, _ := s.siteDeleteDBs(r, a.ID)
		return got, code
	}
	if got, code := call("admin", own+","+free+","+own); code != 0 || len(got) != 2 {
		t.Fatalf("admin own+free: %v %d", got, code)
	}
	if _, code := call("admin", other); code != 404 {
		t.Fatalf("another website's database: %d", code)
	}
	if _, code := call("developer", free); code != 404 {
		t.Fatalf("developer took an unassigned database: %d", code)
	}
	if got, code := call("developer", own); code != 0 || len(got) != 1 {
		t.Fatalf("developer own: %v %d", got, code)
	}
	if _, code := call("admin", "nope"); code != 404 {
		t.Fatalf("unknown id: %d", code)
	}
}
