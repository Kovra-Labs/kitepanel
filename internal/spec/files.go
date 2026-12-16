package spec

import (
	"errors"
	"strings"
)

// Files

// FSScope is the file manager root chosen by the panel from the user's permissions:
// "/" for admins, or a website folder (operations then act for the site user).
type FSScope struct {
	Root  string `json:"root"`
	Owner string `json:"owner,omitempty"` // kpN for website scopes
	Flat  bool   `json:"flat,omitempty"`  // website without folders of the panel inside
}

func (s FSScope) Validate() error {
	if s.Root == "/" && s.Owner == "" {
		return nil
	}
	d, ok := strings.CutPrefix(s.Root, WebRoot+"/")
	if !ok || !ValidDomain(d) || !ValidSysUser(s.Owner) {
		return errors.New("invalid file scope")
	}
	return nil
}

func (s FSScope) Site() bool { return s.Owner != "" }

// FilesArchive is the payload of files.compress / files.extract.
type FilesArchive struct {
	Scope  FSScope  `json:"scope"`
	Paths  []string `json:"paths,omitempty"` // compress: item names inside Dir
	Dir    string   `json:"dir"`             // folder holding the items or the archive
	Name   string   `json:"name"`            // archive to create or extract
	Format string   `json:"format,omitempty"`
}

// Docker
