package spec

import "testing"

const goodHash = "$2a$08$abcdefghijklmnopqrstuuOQiyCxlgf/oeuTqixKmWdcYUh4Hjl0a"

func TestSiteExtrasRejectConfigInjection(t *testing.T) {
	bad := []SiteExtras{
		{Redirects: []Redirect{{From: "/a; return 200", To: "/b", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "/b\"; root /", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "/b$host", Code: 301}}},
		{Redirects: []Redirect{{From: "/a{", To: "/b", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "/b\n", Code: 301}}},
		{Redirects: []Redirect{{From: "a", To: "/b", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "javascript:alert(1)", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "/b", Code: 200}}},
		{Redirects: []Redirect{{From: "/.well-known/acme-challenge/x", To: "/b", Code: 301}}},
		{Redirects: []Redirect{{From: "/a", To: "/b?x=1", Code: 301, Prefix: true}}},
		{Redirects: []Redirect{{From: "/a", To: "/b", Code: 301}, {From: "/a", To: "/c", Code: 302}}},
		{Protect: &Protect{Enabled: true, Path: "/", Users: nil}},
		{Protect: &Protect{Enabled: true, Path: "/", Users: []ProtectUser{{Name: "a:b", Hash: goodHash}}}},
		{Protect: &Protect{Enabled: true, Path: "/", Users: []ProtectUser{{Name: "a", Hash: "plain"}}}},
		{Protect: &Protect{Enabled: true, Path: "/x y", Users: []ProtectUser{{Name: "a", Hash: goodHash}}}},
		{Maintenance: &Maintenance{Enabled: true, AllowIPs: []string{"1.2.3.4; allow all"}}},
		{PHP: &PHPSettings{MemoryMB: 99999}},
		{PHP: &PHPSettings{MaxChildren: 1000}},
	}
	for i, e := range bad {
		if e.Validate() == nil {
			t.Errorf("case %d accepted: %+v", i, e)
		}
	}
	good := SiteExtras{
		Redirects:   []Redirect{{From: "/old-page", To: "https://example.com/new?a=1#x", Code: 301}, {From: "/blog/", To: "/news/", Code: 308, Prefix: true}},
		Protect:     &Protect{Enabled: true, Path: "/wp-admin", Users: []ProtectUser{{Name: "boss", Hash: goodHash}}},
		Maintenance: &Maintenance{Enabled: true, AllowIPs: []string{"203.0.113.7", "2001:db8::/32"}},
		PHP:         &PHPSettings{MemoryMB: 256, MaxExecution: 120, MaxInputVars: 3000, MaxChildren: 20},
	}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGitDeployRejectsUnknownRuntimes(t *testing.T) {
	g := GitDeploy{Site: Site{Domain: "a.example", User: "kpa", Type: "php"}, Repo: "https://github.com/o/r.git", Branch: "main", Dir: ".", Runtimes: Runtimes{"nodejs": "../../bin"}}
	if err := g.Validate(); err == nil {
		t.Fatal("accepted a runtime version that is not in the catalog")
	}
}
