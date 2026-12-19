package api

import (
	"net/http"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// Server security (admins): firewall, SSH and Fail2ban. Every change is a job; the
// agent always keeps the SSH and panel ports open so a change cannot lock you out.

func (s *Server) securityOverview(w http.ResponseWriter, r *http.Request) {
	data, ok := s.fileCall(w, r, protocol.ReqSecurityOverview, map[string]any{})
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"panel_port": s.panelPort(), "status": data})
}

func (s *Server) securityJob(w http.ResponseWriter, r *http.Request, j spec.SecurityJob, title, action, target string) {
	if p := s.panelPort(); p > 0 {
		j.KeepPorts = append(j.KeepPorts, p)
	}
	if err := j.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	u := userFrom(r.Context())
	job, err := s.queueJobMeta(r.Context(), &u.ID, nil, spec.ActionSecurity, title, "", j, map[string]any{"op": j.Op})
	if err != nil {
		jobErr(w, r, err)
		return
	}
	s.audit(r, action, target)
	writeJSON(w, 202, job)
}

func (s *Server) firewallToggle(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("op") {
	case "enable":
		s.securityJob(w, r, spec.SecurityJob{Op: "ufw_enable"}, "Enable firewall", "security.firewall.enable", "ufw")
	case "disable":
		s.securityJob(w, r, spec.SecurityJob{Op: "ufw_disable"}, "Disable firewall", "security.firewall.disable", "ufw")
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) firewallAdd(w http.ResponseWriter, r *http.Request) {
	var in spec.FirewallRule
	if !readJSON(w, r, &in) {
		return
	}
	target := in.Action + " " + in.Port + "/" + in.Proto
	if in.From != "" {
		target += " from " + in.From
	}
	s.securityJob(w, r, spec.SecurityJob{Op: "ufw_add", Rule: &in}, "Firewall: "+target, "security.firewall.add", target)
}

func (s *Server) firewallDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Number int    `json:"number"`
		Expect string `json:"expect"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.securityJob(w, r, spec.SecurityJob{Op: "ufw_delete", Number: in.Number, Expect: in.Expect}, "Delete firewall rule", "security.firewall.delete", truncate(in.Expect, 200))
}

func (s *Server) firewallDefault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Incoming string `json:"incoming"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.securityJob(w, r, spec.SecurityJob{Op: "ufw_default", Incoming: in.Incoming}, "Firewall default: "+in.Incoming+" incoming", "security.firewall.default", in.Incoming)
}

func (s *Server) sshSave(w http.ResponseWriter, r *http.Request) {
	var in spec.SSHConfig
	if !readJSON(w, r, &in) {
		return
	}
	if p := s.panelPort(); in.Port == p {
		writeErr(w, 400, "SSH cannot use the panel's port")
		return
	}
	s.securityJob(w, r, spec.SecurityJob{Op: "ssh", SSH: &in}, "Update SSH settings", "security.ssh",
		truncate(spec.SSHSummary(in), 200))
}

func (s *Server) jailSave(w http.ResponseWriter, r *http.Request) {
	var in spec.JailConfig
	if !readJSON(w, r, &in) {
		return
	}
	s.securityJob(w, r, spec.SecurityJob{Op: "jail", Jail: &in}, "Update Fail2ban SSH jail", "security.fail2ban", "sshd")
}

func (s *Server) jailBan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IP string `json:"ip"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	op := r.PathValue("op")
	kind := map[string]string{"ban": protocol.ReqSecurityBan, "unban": protocol.ReqSecurityUnban}[op]
	if kind == "" {
		writeErr(w, 404, "not found")
		return
	}
	jail := r.PathValue("jail")
	if op == "ban" && s.isOwnIP(r, in.IP) {
		writeErr(w, 400, "that is your own IP address")
		return
	}
	data, ok := s.fileCall(w, r, kind, map[string]any{"jail": jail, "ip": in.IP})
	if !ok {
		return
	}
	s.audit(r, "security.fail2ban."+op, jail+" "+in.IP)
	writeRaw(w, data)
}

func (s *Server) isOwnIP(r *http.Request, ip string) bool { return ip != "" && ip == s.clientIP(r) }
