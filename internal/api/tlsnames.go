package api

import (
	"context"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/tlsutil"
)

// selfTLS is the panel's own self-signed certificate. Addresses admins open the panel
// with (a public IP behind NAT, a domain) are added to it, so the name check of browsers
// and curl passes. Agents pin its key, so it is reissued with the same key, and only once
// every agent accepts that.
type selfTLS struct {
	certFile, keyFile string
	reload            func() error
	mu                sync.Mutex
	pending           map[string]bool
}

// panelHost returns the host of a request if it is a public IP or a domain name.
func panelHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
			return ""
		}
		return ip.String()
	}
	if host == "localhost" || !spec.ValidDomain(host) {
		return ""
	}
	return host
}

// noteHost remembers the address an owner or admin opened the panel with.
func (s *Server) noteHost(r *http.Request, role string) {
	t := s.selfTLS
	if t == nil || (role != auth.RoleOwner && role != auth.RoleAdmin) {
		return
	}
	host := panelHost(r)
	if host == "" || tlsutil.Covers(t.certFile, host) {
		return
	}
	t.mu.Lock()
	if t.pending == nil {
		t.pending = map[string]bool{}
	}
	if len(t.pending) < 8 {
		t.pending[host] = true
	}
	t.mu.Unlock()
	go s.addCertNames(context.WithoutCancel(r.Context()))
}

// addCertNames reissues the certificate with the noted addresses once every agent pins
// the key; until then it waits (it runs again when an agent connects).
func (s *Server) addCertNames(ctx context.Context) {
	t := s.selfTLS
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.pending) == 0 {
		return
	}
	servers, err := s.store.ListServers(ctx, nil)
	if err != nil {
		return
	}
	for _, sv := range servers {
		if !s.hub.KeyPinned(sv.ID) {
			return // an agent that pins only the certificate would be locked out
		}
	}
	hosts := slices.Sorted(maps.Keys(t.pending))
	if err := tlsutil.AddNames(t.certFile, t.keyFile, hosts); err != nil {
		slog.Warn("panel certificate not updated", "err", err)
		t.pending = nil
		return
	}
	if err := t.reload(); err != nil {
		slog.Error("reloading the panel certificate", "err", err)
		return
	}
	slog.Info("panel certificate now covers", "hosts", hosts)
	t.pending = nil
}

// apiKeyPin is what scripts need to reach the API safely over the self-signed
// certificate: curl --pinnedpubkey checks the key, so -k only skips the CA check.
func (s *Server) apiKeyPin(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"pin": s.spkiPin, "self_signed": s.selfTLS != nil})
}
