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

// The Docker page monitors and deletes only: containers are run by Docker Compose websites.
func (s *Server) dockerContainerRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.dockerCall(w, r, protocol.ReqDockerAction, map[string]any{"id": id, "action": "remove"}) {
		s.audit(r, "docker.container.remove", id)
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

func (s *Server) dockerJob(j spec.DockerJob, title, auditAction, target string, w http.ResponseWriter, r *http.Request) {
	if err := j.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	u := userFrom(r.Context())
	job, err := s.queueJobOnce(r.Context(), &u.ID, nil, spec.ActionDocker, title, "", j, map[string]any{"op": j.Op, "target": j.Project})
	if err != nil {
		jobErr(w, r, err)
		return
	}
	s.audit(r, auditAction, target)
	writeJSON(w, 202, job)
}

func (s *Server) dockerProjectDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Volumes bool `json:"volumes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	s.dockerJob(spec.DockerJob{Op: "compose_delete", Project: name, Volumes: in.Volumes}, "Delete project "+name, "docker.project.delete", name, w, r)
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
