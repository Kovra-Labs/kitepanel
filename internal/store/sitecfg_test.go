package store

import (
	"context"
	"testing"
)

func TestSiteWebSettings(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	x := &Site{Domain: "a.com", Type: "php", Aliases: []string{}}
	if err := s.CreateSite(ctx, x); err != nil {
		t.Fatal(err)
	}
	got, _ := s.SiteByID(ctx, x.ID)
	if got.ErrorPages != "panel" || got.DocRoot != "public" || got.NginxCustom {
		t.Fatalf("defaults: %+v", got)
	}
	if err := s.SetSiteErrorPages(ctx, x.ID, "custom", map[string]string{"404": "<p>x</p>"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteNginx(ctx, x.ID, "server {}\n"); err != nil {
		t.Fatal(err)
	}
	got.DocRoot = "public_html"
	if err := s.UpdateSite(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SiteByID(ctx, x.ID)
	if got.ErrorPages != "custom" || got.ErrorHTML["404"] != "<p>x</p>" || got.DocRoot != "public_html" || got.NginxConf != "server {}\n" || !got.NginxCustom {
		t.Fatalf("round trip: %+v", got)
	}
	// A settings update (developer) leaves the admin's nginx config and the error pages alone.
	if got.NginxConf == "" || got.ErrorHTML == nil {
		t.Fatal("update dropped other settings")
	}
}

// An alias under another website's wildcard would take that subdomain over (nginx prefers exact names).
func TestDomainTakenByWildcard(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	victim := &Site{Domain: "victim.com", Type: "php", Aliases: []string{}}
	if err := s.CreateSite(ctx, victim); err != nil {
		t.Fatal(err)
	}
	other := &Site{Domain: "a.com", Type: "php", Aliases: []string{}}
	if err := s.CreateSite(ctx, other); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.DomainTaken(ctx, []string{"a.com", "app.victim.com"}, other.ID); n != "" {
		t.Fatalf("no wildcard yet, but %q reported taken", n)
	}
	if err := s.SetSiteCertMode(ctx, victim.ID, true, "cf"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app.victim.com", "x.y.victim.com", "*.victim.com", "victim.com"} {
		if n, _ := s.DomainTaken(ctx, []string{"a.com", name}, other.ID); n != name {
			t.Errorf("%s: got %q", name, n)
		}
	}
	if n, _ := s.DomainTaken(ctx, []string{"notvictim.com", "victim.com.evil.net"}, other.ID); n != "" {
		t.Errorf("unrelated name %q reported taken", n)
	}
	if n, _ := s.DomainTaken(ctx, []string{"victim.com", "app.victim.com"}, victim.ID); n != "" {
		t.Errorf("own names reported taken: %q", n)
	}
}
