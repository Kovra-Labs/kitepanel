package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/kitepanel/kitepanel/internal/store"
)

func TestExtrasKeepHashesAndHideThem(t *testing.T) {
	in := extrasView{}
	in.Protect.Enabled, in.Protect.Path = true, "/admin"
	in.Protect.Users = []protectUserView{{Name: "boss", Password: "first-pass-1"}}
	e, err := buildExtras(in, nil)
	if err != nil || e.Validate() != nil {
		t.Fatal(err, e.Validate())
	}
	h := e.Protect.Users[0].Hash
	if bcrypt.CompareHashAndPassword([]byte(h), []byte("first-pass-1")) != nil {
		t.Fatal("hash does not match the password")
	}
	// Saving again without a password keeps the hash; a new user needs one.
	in.Protect.Users = []protectUserView{{Name: "boss"}}
	e2, err := buildExtras(in, e)
	if err != nil || e2.Protect.Users[0].Hash != h {
		t.Fatal("hash not kept", err)
	}
	in.Protect.Users = append(in.Protect.Users, protectUserView{Name: "guest"})
	if _, err := buildExtras(in, e); err == nil {
		t.Fatal("a user without a password was accepted")
	}
	in.Protect.Users = []protectUserView{{Name: "boss", Password: "short"}}
	if _, err := buildExtras(in, e); err == nil {
		t.Fatal("short password accepted")
	}

	p := newTestPanel(t, "admin")
	p.login("")
	x := &store.Site{Domain: "a.test", Type: "static"}
	if err := p.st.CreateSite(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	b, _ := jsonMarshal(e)
	p.st.SetSiteExtras(context.Background(), x.ID, b)
	w, _ := p.do("GET", "/api/sites/"+x.ID+"/extras", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "$2a$") || !strings.Contains(w.Body.String(), `"boss"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if siteSpec(mustSite(t, p.st, x.ID)).Extras.Protect.Users[0].Hash != h {
		t.Fatal("the agent spec lost the hash")
	}
	// An empty form clears everything.
	e3, _ := buildExtras(extrasView{}, e)
	if !e3.Empty() {
		t.Fatalf("not empty: %+v", e3)
	}
}

func mustSite(t *testing.T, st *store.Store, id string) *store.Site {
	x, err := st.SiteByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func jsonMarshal(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
