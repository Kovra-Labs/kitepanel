package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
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
	x, ok := s.loadSiteForChange(w, r)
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
	if x.Status == "deleting" { // webhooks come here without loadSiteForChange
		return nil, 409, errSiteDeleting
	}
	g := siteGit(x)
	if g.Repo == "" {
		return nil, 409, "set up Git deploy first"
	}
	s.openEnv(x) // a webhook loads the website without it
	j := gitJob(x, g)
	j.Runtimes = s.runtimesFor(x)
	if err := j.Validate(); err != nil {
		return nil, 422, err.Error()
	}
	job, err := s.queueJobOnce(r.Context(), userID, &x.ID, spec.ActionGitDeploy, "Deploy "+x.Domain+" from Git ("+g.Branch+")", "", j, nil)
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
	x, ok := s.loadSiteForChange(w, r)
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
	x, ok := s.loadSiteForChange(w, r)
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

// hookIgnored says why a webhook call needs no deploy: it is not a push to branch, or it
// deletes it. A call without any of the known fields (curl, other services) deploys.
func hookIgnored(h http.Header, raw []byte, branch string) string {
	if ev := h.Get("X-GitHub-Event"); ev != "" && ev != "push" { // Gitea and Forgejo send it too
		return "not a push"
	}
	// GitHub's default content type is a form with the JSON in "payload".
	if ct, _, _ := mime.ParseMediaType(h.Get("Content-Type")); ct == "application/x-www-form-urlencoded" {
		if v, err := url.ParseQuery(string(raw)); err == nil && v.Get("payload") != "" {
			raw = []byte(v.Get("payload"))
		}
	}
	var body struct {
		Ref     string `json:"ref"`
		After   string `json:"after"`
		Deleted bool   `json:"deleted"`
		Push    struct {
			Changes []struct {
				New *struct {
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"new"`
			} `json:"changes"`
		} `json:"push"` // Bitbucket
	}
	_ = json.Unmarshal(raw, &body)
	if body.Ref != "" && body.Ref != "refs/heads/"+branch {
		return "another branch"
	}
	if body.Deleted || body.After != "" && strings.Trim(body.After, "0") == "" {
		return "the branch was deleted"
	}
	if len(body.Push.Changes) > 0 {
		for _, c := range body.Push.Changes {
			if c.New != nil && c.New.Type == "branch" && c.New.Name == branch {
				return ""
			}
		}
		return "another branch"
	}
	return ""
}

// gitHook is called by GitHub, GitLab, Gitea… on push. It needs no session: the secret
// address is the credential. Wrong tokens count against the caller's IP.
func (s *Server) gitHook(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if ok, _ := s.hookIP.Allowed(ip); !ok {
		writeErr(w, 429, "too many attempts")
		return
	}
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
	// GitHub sends up to 25 MB; a cut body would hide the branch.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 25<<20))
	if err != nil {
		writeErr(w, 413, "request body too large")
		return
	}
	if why := hookIgnored(r.Header, raw, g.Branch); why != "" {
		writeJSON(w, 200, map[string]string{"status": "ignored: " + why})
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
