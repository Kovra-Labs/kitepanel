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
