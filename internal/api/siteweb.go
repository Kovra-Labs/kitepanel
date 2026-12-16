package api

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// The web server a website runs behind nginx, and its config.

// pickWebPort finds a local port no website uses. The agent refuses it if another program has it.
func (s *Server) pickWebPort(ctx context.Context, exceptID string) (int, error) {
	for range 200 {
		p := spec.WebPortMin + rand.IntN(spec.WebPortMax-spec.WebPortMin+1)
		if p == s.panelPort() {
			continue
		}
		d, err := s.store.PortTaken(ctx, p, exceptID)
		if err != nil {
			return 0, err
		}
		if d == "" {
			return p, nil
		}
	}
	return 0, errors.New("no free local port")
}

// setWebServer changes a website's web server; another one starts with its generated config.
func setWebServer(x *store.Site, id string) error {
	if id == "" || id == x.WebServer {
		return nil
	}
	if x.NginxConf != "" {
		return conflict("this website uses its own nginx config, which decides who answers: switch back to the generated config in the Nginx tab first")
	}
	x.WebServer, x.WebPort, x.WebConf = id, 0, ""
	return nil
}

// sitesUsingWeb lists the websites that run a web server of the App Store.
func (s *Server) sitesUsingWeb(ctx context.Context, appID string) ([]string, error) {
	sites, err := s.store.ListSites(ctx, nil)
	var out []string
	for _, x := range sites {
		if x.WebServer == appID && appID != spec.WebNginx {
			out = append(out, x.Domain)
		}
	}
	return out, err
}

// webSiteOK guards the handlers of the website's own web server: 404 when it has none.
func webSiteOK(w http.ResponseWriter, x *store.Site) bool {
	if spec.WebServers[x.WebServer] == "" {
		writeErr(w, 404, "this website is served by Nginx itself")
		return false
	}
	return true
}

// getWeb returns the web server config on the server and whether it is the user's own.
func (s *Server) getWeb(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok || !webSiteOK(w, x) {
		return
	}
	sv, err := s.onlineHost(r.Context())
	if err != nil {
		jobErr(w, r, err)
		return
	}
	res, err := s.hub.Request(r.Context(), sv.ID, protocol.Request{Kind: protocol.ReqSiteVhost, Domain: x.Domain, Log: "web"})
	if err != nil || res.Error != "" {
		writeErr(w, 502, "could not read the config from the server agent")
		return
	}
	var out struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(res.Data, &out)
	if out.Text == "" { // not applied (yet): show what was saved
		out.Text = x.WebConf
	}
	writeJSON(w, 200, map[string]any{"custom": x.WebCustom, "config": out.Text})
}

// putWeb saves a website's own web server config (reset: back to the generated one). The
// agent tests it as the website's user and keeps the previous one if it does not work.
func (s *Server) putWeb(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Config string `json:"config"`
		Reset  bool   `json:"reset"`
	}
	if !readJSONLimit(w, r, &in, 1<<20) {
		return
	}
	x, ok := s.loadSiteForChange(w, r)
	if !ok || !webSiteOK(w, x) {
		return
	}
	if in.Reset {
		in.Config = ""
	} else if strings.TrimSpace(in.Config) == "" {
		writeErr(w, 422, "the config is empty")
		return
	}
	x.WebConf = in.Config
	sp := siteSpec(x)
	sp.Normalize()
	if err := sp.Validate(); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	x.WebConf = sp.WebConf
	if err := s.store.SetSiteWebConf(r.Context(), x.ID, x.WebConf); err != nil {
		internalErr(w, r, err)
		return
	}
	detail := x.WebServer + " custom"
	if in.Reset {
		detail = x.WebServer + " reset"
	}
	s.applySite(w, r, x, "site.web_config", detail)
}
