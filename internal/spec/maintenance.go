package spec

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Repair: checks the host and fixes what is safe to fix automatically.

const ActionRepair = "system.repair"

// RepairJob carries the websites the panel knows, so their configs can be re-checked.
type RepairJob struct {
	Sites []Site `json:"sites"`
}

func (j *RepairJob) Validate() error {
	if len(j.Sites) > 5000 {
		return errors.New("too many websites")
	}
	for i := range j.Sites {
		j.Sites[i].Normalize()
		if err := j.Sites[i].Validate(); err != nil {
			return fmt.Errorf("%s: %w", j.Sites[i].Domain, err)
		}
	}
	return nil
}

// Repair statuses.
const (
	RepairOK    = "ok"
	RepairFixed = "fixed"
	RepairWarn  = "warn"
	RepairFail  = "fail"
	RepairSkip  = "skip"
)

// RepairItem is one line of the repair report.
type RepairItem struct {
	Area   string   `json:"area"` // panel | system | services | websites
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Detail string   `json:"detail,omitempty"`
	Log    []string `json:"log,omitempty"` // tail of the service log, when relevant
}

// Clean up: frees disk space. A scan only measures; a clean removes the chosen items.

const ActionClean = "system.clean"

// Clean-up items. Every path they touch is fixed in the agent, never sent by the panel.
var CleanItems = []string{"packages", "journal", "logs", "tmp", "crash", "docker", "backups", "sitelogs"}

type CleanJob struct {
	Scan        bool     `json:"scan"`
	Items       []string `json:"items"`
	KeepBackups int      `json:"keep_backups"` // newest backups kept per website/database
	LogMB       int      `json:"log_mb"`       // website logs larger than this are emptied
}

func (j *CleanJob) Validate() error {
	if j.Scan {
		j.Items = slices.Clone(CleanItems)
	}
	if len(j.Items) == 0 {
		return errors.New("choose what to clean")
	}
	seen := map[string]bool{}
	for _, it := range j.Items {
		if !slices.Contains(CleanItems, it) || seen[it] {
			return errors.New("invalid clean-up item")
		}
		seen[it] = true
	}
	if j.KeepBackups < 1 || j.KeepBackups > 100 {
		return errors.New("keep between 1 and 100 backups")
	}
	if j.LogMB < 1 || j.LogMB > 100000 {
		return errors.New("log size limit must be between 1 and 100000 MB")
	}
	return nil
}

// CleanItem is one line of a clean-up scan or result.
type CleanItem struct {
	ID     string `json:"id"`
	Bytes  int64  `json:"bytes"`           // reclaimable (scan) or freed (clean)
	Count  int    `json:"count,omitempty"` // files, packages or backups
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
	Skip   bool   `json:"skip,omitempty"` // not available on this server
}

// ActionAgentUpdate replaces the agent binary with a signed release; the agent then restarts.
const ActionAgentUpdate = "agent.update"

var (
	repoRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	semverRe = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
)

type AgentUpdate struct {
	Repo    string `json:"repo"`    // GitHub owner/repo
	Version string `json:"version"` // MAJOR.MINOR.PATCH, without "v"
}

func (u *AgentUpdate) Validate() error {
	if !repoRe.MatchString(u.Repo) || strings.Contains(u.Repo, "..") {
		return errors.New("invalid repository")
	}
	if !semverRe.MatchString(u.Version) {
		return errors.New("invalid version")
	}
	return nil
}
