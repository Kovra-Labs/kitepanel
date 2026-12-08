package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/secure"
	"github.com/kitepanel/kitepanel/internal/store"
)

var (
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	nameRe  = regexp.MustCompile(`^[\p{L}\p{N} ._()-]{1,64}$`)
)

type serverView struct {
	*store.Server
	Metrics *protocol.Metrics `json:"metrics,omitempty"`
	DryRun  bool              `json:"dry_run"`
}

// local returns the host this panel manages; ok=false when no agent was ever enrolled.
func (s *Server) local(ctx context.Context) (*store.Server, bool) {
	sv, err := s.store.LocalServer(ctx)
	if err != nil {
		return nil, false
	}
	sv.Online = s.hub.Online(sv.ID)
	return sv, true
}

func (s *Server) getLocal(w http.ResponseWriter, r *http.Request) {
	sv, ok := s.local(r.Context())
	if !ok {
		writeJSON(w, 200, map[string]any{"enrolled": false})
		return
	}
	v := serverView{Server: sv, DryRun: s.hub.DryRun(sv.ID)}
	if m, ok := s.hub.Latest()[sv.ID]; ok {
		v.Metrics = &m
	}
	writeJSON(w, 200, v)
}

func (s *Server) localMetrics(w http.ResponseWriter, r *http.Request) {
	sv, ok := s.local(r.Context())
	if !ok {
		writeJSON(w, 200, []store.MetricPoint{})
		return
	}
	ranges := map[string][2]int64{"1h": {3600, 60}, "24h": {86400, 300}, "7d": {7 * 86400, 1800}, "30d": {30 * 86400, 7200}}
	rg, ok := ranges[r.URL.Query().Get("range")]
	if !ok {
		rg = ranges["1h"]
	}
	pts, err := s.store.MetricHistory(r.Context(), sv.ID, time.Now().Unix()-rg[0], rg[1])
	if err != nil {
		internalErr(w, r, err)
		return
	}
	writeJSON(w, 200, pts)
}

// Categories

func (s *Server) listCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := s.store.ListCategories(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	writeJSON(w, 200, cats)
}

func (s *Server) saveCategory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Description string `json:"description"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) || !colorRe.MatchString(in.Color) || len(in.Description) > 255 {
		writeErr(w, 422, "invalid name, color (#rrggbb) or description (max 255)")
		return
	}
	c := &store.Category{Name: in.Name, Color: strings.ToLower(in.Color), Description: strings.TrimSpace(in.Description)}
	if r.PathValue("id") != "" {
		id, ok := pathID(r)
		if !ok {
			writeErr(w, 404, "category not found")
			return
		}
		c.ID = id
	}
	if err := s.store.SaveCategory(r.Context(), c); err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeErr(w, 409, "category name already exists")
		case isNotFound(err):
			writeErr(w, 404, "category not found")
		default:
			internalErr(w, r, err)
		}
		return
	}
	s.audit(r, "category.saved", c.Name)
	writeJSON(w, 200, c)
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "category not found")
		return
	}
	if err := s.store.DeleteCategory(r.Context(), id); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "category.deleted", id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Agent endpoints

func (s *Server) agentEnroll(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if ok, _ := s.enrollIP.Allowed(ip); !ok {
		writeErr(w, 429, "too many attempts")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	id, err := s.store.ConsumeEnrollToken(r.Context(), secure.Hash(in.Token))
	if err != nil {
		s.enrollIP.Fail(ip)
		writeErr(w, 401, "invalid or expired token")
		return
	}
	secret := secure.Token(32)
	if err := s.store.SetServerSecret(r.Context(), id, secure.Hash(secret)); err != nil {
		internalErr(w, r, err)
		return
	}
	s.hub.Kick(id) // a re-enrolled server invalidates the old agent
	s.store.Audit(r.Context(), nil, "agent", "server.enrolled", "#"+id, ip)
	writeJSON(w, 200, map[string]any{"server_id": id, "secret": secret})
}

func (s *Server) agentWS(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if ok, _ := s.enrollIP.Allowed(ip); !ok {
		writeErr(w, 429, "too many attempts")
		return
	}
	idStr, secret, ok := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
	if !ok || secret == "" {
		s.enrollIP.Fail(ip)
		writeErr(w, 401, "unauthorized")
		return
	}
	var sv *store.Server
	var err error
	if store.ValidID(idStr) {
		sv, err = s.store.ServerByID(r.Context(), idStr)
	} else if _, nerr := strconv.ParseInt(idStr, 10, 64); nerr == nil {
		// Agents enrolled before v0.6 still send their old numeric id.
		sv, err = s.store.ServerBySecretHash(r.Context(), secure.Hash(secret))
	} else {
		err = store.ErrNotFound
	}
	if err != nil || sv.SecretHash == "" || !secure.Equal(sv.SecretHash, secure.Hash(secret)) {
		s.enrollIP.Fail(ip)
		writeErr(w, 401, "unauthorized")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.hub.ServeAgent(r.Context(), conn, sv.ID, ip)
}

// Browser realtime channel

func (s *Server) browserWS(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	opts := &websocket.AcceptOptions{}
	if s.cfg.DevCORS != "" {
		opts.OriginPatterns = []string{strings.TrimPrefix(strings.TrimPrefix(s.cfg.DevCORS, "http://"), "https://")}
	}
	conn, err := websocket.Accept(w, r, opts) // rejects cross-origin requests by default
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ids, err := s.allowedSites(r.Context(), u)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &hub.Client{UserID: u.ID, All: auth.AllSites(u.Role), Sites: map[string]bool{}, Send: make(chan []byte, 64), Close: cancel}
	for _, id := range ids {
		c.Sites[id] = true
	}
	s.hub.AddClient(c)
	defer s.hub.RemoveClient(c)
	ctx = conn.CloseRead(ctx) // browser only listens; ctx ends when the socket closes
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-c.Send:
			if err := writeWS(ctx, conn, msg); err != nil {
				return
			}
		case <-ping.C:
			if err := conn.Ping(ctx); err != nil {
				return
			}
		}
	}
}

func writeWS(ctx context.Context, conn *websocket.Conn, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, msg)
}
