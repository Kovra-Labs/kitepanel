package spec

import (
	"errors"
	"slices"
	"strings"
)

// Cron

type Cron struct {
	ID         string `json:"id"`
	SiteID     string `json:"site_id"` // "" = system job (root)
	SiteDomain string `json:"site_domain,omitempty"`
	SiteUser   string `json:"site_user,omitempty"`
	SiteFlat   bool   `json:"site_flat,omitempty"`
	Schedule   string `json:"schedule"`
	Command    string `json:"command"`
	Enabled    bool   `json:"enabled"`
	// Runtime versions the job's PATH points to (the website's own, else the server defaults).
	Runtimes Runtimes `json:"runtimes,omitempty"`
}

var cronMacros = []string{"@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}

func ValidSchedule(s string) bool {
	s = strings.TrimSpace(s)
	if slices.Contains(cronMacros, s) {
		return true
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return false
	}
	for _, x := range f {
		if len(x) > 40 || !cronFldRe.MatchString(x) {
			return false
		}
	}
	return true
}

func ValidCommand(c string) bool {
	return len(strings.TrimSpace(c)) > 0 && len(c) <= 1000 && !strings.ContainsAny(c, "\n\r\x00")
}

func (c *Cron) Validate() error {
	if !ValidID(c.ID) {
		return errors.New("invalid cron id")
	}
	if !ValidSchedule(c.Schedule) {
		return errors.New("schedule must be 5 cron fields (e.g. */5 * * * *) or @daily, @hourly, …")
	}
	if !ValidCommand(c.Command) {
		return errors.New("command must be one line, max 1000 characters")
	}
	if c.SiteID != "" && (!ValidID(c.SiteID) || !ValidDomain(c.SiteDomain) || !ValidSysUser(c.SiteUser)) {
		return errors.New("invalid website for cron")
	}
	return c.Runtimes.Validate()
}

// RunAs is the Linux user a cron job runs as.
func (c *Cron) RunAs() string {
	if c.SiteID != "" {
		return c.SiteUser
	}
	return "root"
}

// LogPath is where the job's output is appended.
func (c *Cron) LogPath() string {
	if c.SiteID != "" {
		return SiteDataDir(c.SiteDomain, c.SiteFlat) + "/logs/cron-" + c.ID + ".log"
	}
	return CronLogRoot + "/" + c.ID + ".log"
}

type CronSync struct {
	Entries []Cron `json:"entries"`
}
