package spec

import (
	"fmt"
	"testing"
)

func TestDomain(t *testing.T) {
	ok := []string{"example.com", "www.example.co.id", "a-b.example.org", "xn--bcher-kva.example"}
	bad := []string{"localhost", "-a.com", "a..com", "exa mple.com", "example.com;", "ex$ample.com", "a.c", "example.123", "*.example.com", "example.com/x"}
	for _, d := range ok {
		if !ValidDomain(d) {
			t.Errorf("%s should be valid", d)
		}
	}
	for _, d := range bad {
		if ValidDomain(d) {
			t.Errorf("%s should be invalid", d)
		}
	}
}

func TestSiteValidate(t *testing.T) {
	s := Site{ID: tid(1), User: "kp1", Domain: "Example.COM.", Aliases: []string{"www.example.com", "example.com", ""}, Type: "php", PHPVersion: "8.4", UploadMB: 64}
	s.Normalize()
	if err := s.Validate(); err != nil || s.Domain != "example.com" || len(s.Aliases) != 1 {
		t.Fatalf("normalize/validate: %v %+v", err, s)
	}
	for _, p := range []string{"http://10.0.0.1:80", "http://127.0.0.1:80;", "https://127.0.0.1:3000", "http://127.0.0.1:3000/a b", "http://127.0.0.1:99999"} {
		x := Site{ID: tid(1), User: "kp1", Domain: "a.com", Type: "proxy", ProxyURL: p, UploadMB: 1}
		x.Normalize()
		if x.Validate() == nil {
			t.Errorf("proxy %q accepted", p)
		}
	}
	x := Site{ID: tid(1), User: "kp1", Domain: "a.com", Type: "proxy", ProxyURL: "http://127.0.0.1:3000", UploadMB: 1}
	x.Normalize()
	if err := x.Validate(); err != nil {
		t.Fatal(err)
	}
	x.Email = "a@b.com>\nx"
	if x.Validate() == nil {
		t.Fatal("bad email accepted")
	}
}

func TestDatabase(t *testing.T) {
	d := Database{Engine: "mysql", Name: "shop", User: "shop_user", Password: "Abcdefgh1234!"}
	if err := d.Validate(true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"short", "has'quote12345", `back\slash12345`, "space in pass12", "semi;colon12345"} {
		d.Password = p
		if d.Validate(true) == nil {
			t.Errorf("password %q accepted", p)
		}
	}
	d.Password = "Abcdefgh1234!"
	for _, n := range []string{"mysql", "a", "1abc", "a-b", "ab`c", "Upper"} {
		d.Name = n
		if d.Validate(true) == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

func TestCron(t *testing.T) {
	good := []string{"* * * * *", "*/5 * * * *", "0 3 * * 1-5", "@daily", "15,45 */2 1 * *"}
	bad := []string{"* * * *", "* * * * * *", "@every 5m", "* * * * mon", "* * * * *; rm"}
	for _, s := range good {
		if !ValidSchedule(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range bad {
		if ValidSchedule(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
	c := Cron{ID: tid(2), Schedule: "@hourly", Command: "php artisan schedule:run\n* * * * * root id", SiteID: ""}
	if c.Validate() == nil {
		t.Fatal("multi-line command accepted")
	}
	c = Cron{ID: tid(2), Schedule: "@hourly", Command: "php artisan schedule:run", SiteID: tid(3), SiteDomain: "a.com", SiteUser: "kp3"}
	if c.Validate() != nil || c.RunAs() != "kp3" || c.LogPath() != "/www/wwwroot/a.com/logs/cron-"+tid(2)+".log" {
		t.Fatalf("site cron: %+v", c)
	}
}

// tid makes a fixed test id.
func tid(n int) string { return fmt.Sprintf("00000000-0000-7000-8000-%012d", n) }

// Websites made since the UUID ids run as kp<12 hex>; older ones as kp<number>.
func TestFSScopeSiteUsers(t *testing.T) {
	for _, owner := range []string{"kp12", "kp3f2a9c1d7e40"} {
		if err := (FSScope{Root: WebRoot + "/example.com", Owner: owner}).Validate(); err != nil {
			t.Errorf("%s: %v", owner, err)
		}
	}
	bad := []FSScope{
		{Root: WebRoot + "/example.com", Owner: "root"},
		{Root: WebRoot + "/example.com", Owner: "kp3f2a9c1d7e40aa"},
		{Root: WebRoot + "/example.com", Owner: "KP12"},
		{Root: "/etc", Owner: "kp12"},
		{Root: WebRoot + "/../etc", Owner: "kp12"},
		{Root: "/", Owner: "kp12"},
	}
	for _, s := range bad {
		if s.Validate() == nil {
			t.Errorf("%+v accepted", s)
		}
	}
}
