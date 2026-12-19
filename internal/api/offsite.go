package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// offsiteKey holds the sealed off-site storage settings (never returned by GET /api/settings).
const offsiteKey = "offsite"

type offsiteConfig struct {
	Enabled bool `json:"enabled"` // copy every new backup to the bucket
	spec.RemoteStore
}

// offsite returns the stored settings with secrets, or nil when none are saved.
func (s *Server) offsite(ctx context.Context) *offsiteConfig {
	kv, err := s.store.Settings(ctx)
	if err != nil || kv[offsiteKey] == "" {
		return nil
	}
	plain, err := s.sealer.Open(kv[offsiteKey])
	if err != nil {
		slog.Error("cannot decrypt the off-site storage settings")
		return nil
	}
	var c offsiteConfig
	if json.Unmarshal([]byte(plain), &c) != nil {
		return nil
	}
	return &c
}

// offsiteRemote is what a new backup job carries, or nil when copying is off.
func (s *Server) offsiteRemote(ctx context.Context) *spec.RemoteStore {
	if c := s.offsite(ctx); c != nil && c.Enabled {
		r := c.RemoteStore
		return &r
	}
	return nil
}

type offsiteView struct {
	Enabled       bool   `json:"enabled"`
	Endpoint      string `json:"endpoint"`
	Region        string `json:"region"`
	Bucket        string `json:"bucket"`
	Prefix        string `json:"prefix"`
	AccessKey     string `json:"access_key"`
	SecretKey     string `json:"secret_key,omitempty"` // write only
	PathStyle     bool   `json:"path_style"`
	Passphrase    string `json:"passphrase,omitempty"` // write only
	Keep          int    `json:"keep"`
	Configured    bool   `json:"configured"`
	SecretSet     bool   `json:"secret_key_set"`
	PassphraseSet bool   `json:"passphrase_set"`
	ClearPass     bool   `json:"clear_passphrase,omitempty"`
}

func (s *Server) getOffsite(w http.ResponseWriter, r *http.Request) {
	v := offsiteView{Region: "auto", Keep: 14}
	if c := s.offsite(r.Context()); c != nil {
		v = offsiteView{Enabled: c.Enabled, Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: c.Prefix,
			AccessKey: c.AccessKey, PathStyle: c.PathStyle, Keep: c.Keep, Configured: true,
			SecretSet: c.SecretKey != "", PassphraseSet: c.Passphrase != ""}
	}
	writeJSON(w, 200, v)
}

// offsiteInput merges the form with the stored secrets (empty secret fields keep them).
func (s *Server) offsiteInput(w http.ResponseWriter, r *http.Request) (*offsiteConfig, bool) {
	var in offsiteView
	if !readJSON(w, r, &in) {
		return nil, false
	}
	c := offsiteConfig{Enabled: in.Enabled, RemoteStore: spec.RemoteStore{
		Endpoint: strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(in.Endpoint, "https://"), "http://"))),
		Region:   strings.TrimSpace(in.Region), Bucket: strings.TrimSpace(in.Bucket), Prefix: strings.Trim(strings.TrimSpace(in.Prefix), "/"),
		AccessKey: strings.TrimSpace(in.AccessKey), SecretKey: in.SecretKey, PathStyle: in.PathStyle, Passphrase: in.Passphrase, Keep: in.Keep}}
	c.Endpoint = strings.TrimSuffix(c.Endpoint, "/")
	if old := s.offsite(r.Context()); old != nil {
		if c.SecretKey == "" {
			c.SecretKey = old.SecretKey
		}
		if c.Passphrase == "" && !in.ClearPass {
			c.Passphrase = old.Passphrase
		}
	}
	if err := c.Validate(); err != nil {
		writeErr(w, 422, err.Error())
		return nil, false
	}
	return &c, true
}

func (s *Server) putOffsite(w http.ResponseWriter, r *http.Request) {
	c, ok := s.offsiteInput(w, r)
	if !ok {
		return
	}
	b, _ := json.Marshal(c)
	if err := s.store.SetSettings(r.Context(), map[string]string{offsiteKey: s.sealer.Seal(string(b))}); err != nil {
		internalErr(w, r, err)
		return
	}
	detail := c.Endpoint + "/" + c.Bucket
	if c.Passphrase != "" {
		detail += " (encrypted)"
	}
	s.audit(r, "backup.offsite", detail)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteOffsite(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSettings(r.Context(), map[string]string{offsiteKey: ""}); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "backup.offsite", "removed")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// testOffsite checks the form's values (with stored secrets) from the server itself.
func (s *Server) testOffsite(w http.ResponseWriter, r *http.Request) {
	c, ok := s.offsiteInput(w, r)
	if !ok {
		return
	}
	data, code, msg := s.agentFS(r.Context(), protocol.ReqOffsiteTest, toMap(c.RemoteStore))
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	writeRaw(w, data)
}

func (s *Server) listOffsite(w http.ResponseWriter, r *http.Request) {
	c := s.offsite(r.Context())
	if c == nil {
		writeErr(w, 409, "set up off-site storage first")
		return
	}
	if data, ok := s.fileCall(w, r, protocol.ReqOffsiteList, toMap(c.RemoteStore)); ok {
		writeRaw(w, data)
	}
}

// fetchOffsite copies a backup from the bucket back to this server, ready to restore.
func (s *Server) fetchOffsite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		File string `json:"file"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c := s.offsite(r.Context())
	if c == nil {
		writeErr(w, 409, "set up off-site storage first")
		return
	}
	f := spec.OffsiteFetch{Remote: &c.RemoteStore, Kind: in.Kind, Name: in.Name, File: in.File}
	if err := f.Validate(); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	job, err := s.queueJobOnce(r.Context(), actorID(r), nil, spec.ActionOffsiteFetch, "Download backup "+in.File+" from off-site storage", "", f,
		map[string]any{"kind": in.Kind, "name": in.Name, "file": in.File})
	if err != nil {
		jobErr(w, r, err)
		return
	}
	s.audit(r, "backup.offsite_fetch", in.Kind+"/"+in.Name+"/"+in.File)
	writeJSON(w, 202, job)
}

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m
}
