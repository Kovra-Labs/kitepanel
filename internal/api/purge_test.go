package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/store"
)

// The panel forgets databases only when the agent says their data is really gone.
func TestAppPurgedForgetsDatabases(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	for _, d := range []*store.Database{{Engine: "mysql", Name: "shop"}, {Engine: "postgresql", Name: "crm"}} {
		d.Username = d.Name
		if err := p.st.CreateDatabase(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { l, _ := p.st.ListDatabases(ctx, nil); return len(l) }
	job := func(app string) *store.Job {
		return &store.Job{Action: catalog.ActionRemove, Params: `{"action":"remove","app":"` + app + `","version":"11.8","purge":true}`}
	}
	purged := json.RawMessage(`{"purged":true}`)

	p.s.onJobDone(ctx, job("mariadb"), protocol.JobResult{OK: true}) // an older agent ignores purge
	p.s.onJobDone(ctx, job("mariadb"), protocol.JobResult{Error: "boom", Data: purged})
	p.s.onJobDone(ctx, job("redis"), protocol.JobResult{OK: true, Data: purged})
	if count() != 2 {
		t.Fatalf("records were dropped although the data is still there: %d left", count())
	}
	p.s.onJobDone(ctx, job("mariadb"), protocol.JobResult{OK: true, Data: purged})
	l, _ := p.st.ListDatabases(ctx, nil)
	if len(l) != 1 || l[0].Engine != "postgresql" {
		t.Fatalf("got %+v", l)
	}
}
