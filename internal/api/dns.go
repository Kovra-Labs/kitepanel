package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// DNS provider accounts for wildcard certificates. Tokens are encrypted at rest and only
// ever sent to the agent inside a certificate job.

const dnsKey = "dns_accounts"

type dnsAccount struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Sealed    string `json:"sealed,omitempty"`
	Hint      string `json:"hint"` // last 4 characters of the token
	CreatedAt int64  `json:"created_at"`
}

var dnsMu sync.Mutex

func (s *Server) loadDNS(ctx context.Context) ([]dnsAccount, error) {
	kv, err := s.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := []dnsAccount{}
	if raw := kv[dnsKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Server) saveDNS(ctx context.Context, list []dnsAccount) error {
	raw, _ := json.Marshal(list)
	return s.store.SetSettings(ctx, map[string]string{dnsKey: string(raw)})
}

// dnsAuth returns the decrypted credentials of an account.
func (s *Server) dnsAuth(ctx context.Context, id string) (*spec.DNSAuth, error) {
	list, err := s.loadDNS(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.ID == id {
			tok, err := s.sealer.Open(a.Sealed)
			if err != nil {
				return nil, err
			}
			return &spec.DNSAuth{Provider: a.Provider, Token: tok}, nil
		}
	}
	return nil, nil
}

func (s *Server) listDNS(w http.ResponseWriter, r *http.Request) {
	list, err := s.loadDNS(r.Context())
	if err != nil {
		writeErr(w, 500, "could not load DNS accounts")
		return
	}
	for i := range list {
		list[i].Sealed = ""
	}
	writeJSON(w, 200, map[string]any{"accounts": list, "providers": spec.DNSProviders})
}

func (s *Server) createDNS(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Provider string `json:"provider"`
		Token    string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name, in.Token = strings.TrimSpace(in.Name), strings.TrimSpace(in.Token)
	if err := (spec.DNSAuth{Provider: in.Provider, Token: in.Token}).Validate(); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	if in.Name == "" || len(in.Name) > 60 || strings.ContainsAny(in.Name, "<>\"\n") {
		writeErr(w, 422, "enter a name (up to 60 characters)")
		return
	}
	dnsMu.Lock()
	defer dnsMu.Unlock()
	list, err := s.loadDNS(r.Context())
	if err != nil {
		writeErr(w, 500, "could not load DNS accounts")
		return
	}
	if len(list) >= 50 {
		writeErr(w, 422, "too many DNS accounts")
		return
	}
	a := dnsAccount{ID: strings.ToLower(rand.Text()[:12]), Name: in.Name, Provider: in.Provider, Sealed: s.sealer.Seal(in.Token),
		Hint: in.Token[len(in.Token)-4:], CreatedAt: time.Now().Unix()}
	if err := s.saveDNS(r.Context(), append(list, a)); err != nil {
		writeErr(w, 500, "could not save")
		return
	}
	s.audit(r, "dns.account_created", a.Name+" ("+a.Provider+")")
	a.Sealed = ""
	writeJSON(w, 201, a)
}

func (s *Server) deleteDNS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dnsMu.Lock()
	defer dnsMu.Unlock()
	list, err := s.loadDNS(r.Context())
	if err != nil {
		writeErr(w, 500, "could not load DNS accounts")
		return
	}
	i := slices.IndexFunc(list, func(a dnsAccount) bool { return a.ID == id })
	if i < 0 {
		writeErr(w, 404, "DNS account not found")
		return
	}
	sites, _ := s.store.ListSites(r.Context(), nil)
	for _, x := range sites {
		if x.SSLDNS == id {
			writeErr(w, 409, "used by "+x.Domain+": its certificate renews with this account")
			return
		}
	}
	name := list[i].Name
	if err := s.saveDNS(r.Context(), slices.Delete(list, i, i+1)); err != nil {
		writeErr(w, 500, "could not save")
		return
	}
	s.audit(r, "dns.account_deleted", name)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
