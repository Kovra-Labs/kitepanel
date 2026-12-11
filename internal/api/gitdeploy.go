package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/secure"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// gitConfig is stored per website; the webhook token is kept only as a hash.
type gitConfig struct {
	Repo     string `json:"repo"`
	Branch   string `json:"branch"`
	Dir      string `json:"dir"`
	Command  string `json:"command"`
	HookHash string `json:"hook_hash,omitempty"`
}

func siteGit(x *store.Site) gitConfig {
	var g gitConfig
	if x.Git != "" {
		_ = json.Unmarshal([]byte(x.Git), &g)
	}
	return g
}

func (s *Server) saveGit(r *http.Request, x *store.Site, g gitConfig) error {
	raw := ""
	if g.Repo != "" {
		b, _ := json.Marshal(g)
		raw = string(b)
	}
	x.Git = raw
	return s.store.SetSiteGit(r.Context(), x.ID, raw)
}

func gitJob(x *store.Site, g gitConfig) spec.GitDeploy {
	return spec.GitDeploy{Site: siteSpec(x), Repo: g.Repo, Branch: g.Branch, Dir: g.Dir, Command: g.Command}
}

func (s *Server) getGit(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	g := siteGit(x)
	if g.Branch == "" {
		g.Branch = "main"
	}
	if g.Dir == "" {
		g.Dir = "."
	}
	writeJSON(w, 200, map[string]any{"repo": g.Repo, "branch": g.Branch, "dir": g.Dir, "command": g.Command,
		"webhook": g.HookHash != "", "ssh": g.Repo != "" && spec.GitSSH(g.Repo)})
}

func (s *Server) putGit(w http.ResponseWriter, r *http.Request) {
	var in gitConfig
	if !readJSON(w, r, &in) {
		return
	}
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	old := siteGit(x)
	g := gitConfig{Repo: strings.TrimSpace(in.Repo), Branch: strings.TrimSpace(in.Branch), Dir: strings.Trim(strings.TrimSpace(in.Dir), "/"), Command: strings.TrimSpace(in.Command)}
	if g.Repo != "" {
		j := gitJob(x, g)
		if err := j.Validate(); err != nil {
			writeErr(w, 422, err.Error())
			return
		}
		g.Dir = j.Dir
		g.HookHash = old.HookHash
	}
	if err := s.saveGit(r, x, g); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "site.git", x.Domain+" "+g.Repo+" "+g.Branch)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) gitKey(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	if data, ok := s.fileCall(w, r, protocol.ReqDeployKey, map[string]any{"domain": x.Domain, "user": x.SysUser}); ok {
		writeRaw(w, data)
	}
}

func (s *Server) queueGitDeploy(r *http.Request, x *store.Site, userID *string) (*store.Job, int, string) {
	g := siteGit(x)
	if g.Repo == "" {
		return nil, 409, "set up Git deploy first"
	}
	j := gitJob(x, g)
	j.Runtimes = s.runtimesFor(x)
	if err := j.Validate(); err != nil {
		return nil, 422, err.Error()
	}
	job, err := s.queueJob(r.Context(), userID, &x.ID, spec.ActionGitDeploy, "Deploy "+x.Domain+" from Git ("+g.Branch+")", "", j)
	if err != nil {
		var c errConflict
		if errors.As(err, &c) {
			return nil, 409, c.msg
		}
		return nil, 500, "internal error"
	}
	return job, 0, ""
}

func (s *Server) gitDeploy(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	job, code, msg := s.queueGitDeploy(r, x, actorID(r))
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	s.audit(r, "site.git_deploy", x.Domain)
	writeJSON(w, 202, job)
}

// newGitHook makes a webhook address; the token is shown once and stored as a hash.
func (s *Server) newGitHook(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	g := siteGit(x)
	if g.Repo == "" {
		writeErr(w, 409, "set up Git deploy first")
		return
	}
	token := secure.Token(32)
	g.HookHash = secure.Hash("git-hook:" + token)
	if err := s.saveGit(r, x, g); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "site.git_webhook", x.Domain+" new address")
	writeJSON(w, 200, map[string]string{"path": "/api/hooks/git/" + x.ID + "/" + token})
}

func (s *Server) deleteGitHook(w http.ResponseWriter, r *http.Request) {
	x, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	g := siteGit(x)
	g.HookHash = ""
	if err := s.saveGit(r, x, g); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "site.git_webhook", x.Domain+" removed")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// gitHook is called by GitHub, GitLab, Gitea… on push. It needs no session: the secret
// address is the credential. Wrong tokens count against the caller's IP.
func (s *Server) gitHook(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if ok, _ := s.hookIP.Allowed(ip); !ok {
		writeErr(w, 429, "too many attempts")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	id, token := r.PathValue("id"), r.PathValue("token")
	x, err := s.store.SiteByID(r.Context(), id)
	g := gitConfig{}
	if err == nil {
		g = siteGit(x)
	}
	if err != nil || g.HookHash == "" || !secure.Equal(g.HookHash, secure.Hash("git-hook:"+token)) {
		s.hookIP.Fail(ip)
		writeErr(w, 404, "not found")
		return
	}
	// Pushes to other branches do nothing (GitHub, GitLab and Gitea send "ref").
	var body struct {
		Ref string `json:"ref"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Ref != "" && body.Ref != "refs/heads/"+g.Branch {
		writeJSON(w, 200, map[string]string{"status": "ignored: another branch"})
		return
	}
	job, code, msg := s.queueGitDeploy(r, x, nil)
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	s.audit(r, "site.git_deploy", x.Domain+" (webhook)")
	writeJSON(w, 202, map[string]string{"status": "queued", "job": job.ID})
}
