package api

import (
	"net/http"
	"strconv"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// Docker management (admins). Reads and quick actions are agent requests;
// pulls and Compose runs are jobs, so their output shows in Activity.

func (s *Server) dockerCall(w http.ResponseWriter, r *http.Request, kind string, p map[string]any) bool {
	if id, ok := p["id"].(string); ok && id != "" && !spec.ValidDockerID(id) {
		writeErr(w, 400, "invalid id")
		return false
	}
	data, ok := s.fileCall(w, r, kind, p)
	if ok {
		writeRaw(w, data)
	}
	return ok
}

func (s *Server) dockerGet(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := map[string]any{"id": r.PathValue("id"), "name": r.PathValue("name")}
		if t, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil {
			p["tail"] = t
		}
		s.dockerCall(w, r, kind, p)
	}
}

func (s *Server) dockerContainerAction(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	if s.dockerCall(w, r, protocol.ReqDockerAction, map[string]any{"id": id, "action": action}) {
		s.audit(r, "docker.container."+action, id)
	}
}

func (s *Server) dockerRemove(kind, what string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if s.dockerCall(w, r, kind, map[string]any{"id": id}) {
			s.audit(r, "docker."+what+".remove", id)
		}
	}
}

func (s *Server) dockerProjectSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		File string `json:"file"`
		Env  string `json:"env"`
	}
	if !readJSONLimit(w, r, &in, 512<<10) {
		return
	}
	name := r.PathValue("name")
	if !spec.ValidComposeName(name) {
		writeErr(w, 400, "project names use a-z, 0-9, - and _ (max 48)")
		return
	}
	if s.dockerCall(w, r, protocol.ReqDockerProjectSave, map[string]any{"name": name, "file": in.File, "env": in.Env}) {
		s.audit(r, "docker.project.save", name)
	}
}

func (s *Server) dockerJob(j spec.DockerJob, title, auditAction, target string, w http.ResponseWriter, r *http.Request) {
	if err := j.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	u := userFrom(r.Context())
	job, err := s.queueJob(r.Context(), &u.ID, nil, spec.ActionDocker, title, "", j)
	if err != nil {
		jobErr(w, r, err)
		return
	}
	s.audit(r, auditAction, target)
	writeJSON(w, 202, job)
}

func (s *Server) dockerProjectOp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Volumes bool `json:"volumes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name, op := r.PathValue("name"), r.PathValue("op")
	titles := map[string]string{"up": "Start", "down": "Stop", "pull": "Pull images for", "restart": "Restart", "delete": "Delete"}
	if titles[op] == "" {
		writeErr(w, 404, "unknown operation")
		return
	}
	s.dockerJob(spec.DockerJob{Op: "compose_" + op, Project: name, Volumes: in.Volumes}, titles[op]+" project "+name, "docker.project."+op, name, w, r)
}

func (s *Server) dockerPull(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Image string `json:"image"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.dockerJob(spec.DockerJob{Op: "pull", Image: in.Image}, "Pull "+in.Image, "docker.image.pull", in.Image, w, r)
}

func (s *Server) dockerPrune(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Volumes bool `json:"volumes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	target := "containers, images, networks"
	if in.Volumes {
		target += ", volumes"
	}
	s.dockerJob(spec.DockerJob{Op: "prune", Volumes: in.Volumes}, "Clean up Docker", "docker.prune", target, w, r)
}
