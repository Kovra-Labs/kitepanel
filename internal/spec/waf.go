package spec

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// WAF: a light, native-nginx web application firewall.

const ActionWAF = "waf.sync"

type WAFSite struct {
	ID      string    `json:"id"`
	Domain  string    `json:"domain"`
	Enabled bool      `json:"enabled"`
	Mode    string    `json:"mode"` // block | log
	SQLi    bool      `json:"sqli"`
	XSS     bool      `json:"xss"`
	Trav    bool      `json:"traversal"`
	Scanner bool      `json:"scanner"`
	BadUA   bool      `json:"bad_ua"`
	Region  bool      `json:"region"` // apply the global country block list
	CC      WAFCC     `json:"cc"`
	Rules   []WAFRule `json:"rules"`
}

// WAFCC is per-IP request rate limiting (CC / flood protection).
type WAFCC struct {
	Enabled bool `json:"enabled"`
	Rate    int  `json:"rate"`  // requests per second
	Burst   int  `json:"burst"` // extra requests allowed in a burst
}

// WAFRule blocks requests whose URI or user agent contains Pattern (case-insensitive).
type WAFRule struct {
	Field   string `json:"field"` // uri | ua
	Pattern string `json:"pattern"`
	Note    string `json:"note,omitempty"`
}

type WAFAutoBan struct {
	Enabled   bool `json:"enabled"`
	Threshold int  `json:"threshold"` // blocked requests within one minute
	Minutes   int  `json:"minutes"`   // ban length
}

type WAFConfig struct {
	Sites     []WAFSite  `json:"sites"`
	Blacklist []string   `json:"blacklist"` // IPs / CIDRs always blocked
	Whitelist []string   `json:"whitelist"` // IPs / CIDRs never blocked or limited
	Countries []string   `json:"countries"` // ISO 3166-1 alpha-2 codes blocked on sites with Region on
	AutoBan   WAFAutoBan `json:"auto_ban"`
}

var (
	wafPatternRe = regexp.MustCompile(`^[A-Za-z0-9/._\-=?&%:+~@,!* ]{2,128}$`)
	countryRe    = regexp.MustCompile(`^[A-Z]{2}$`)
)

func (r WAFRule) Validate() error {
	if r.Field != "uri" && r.Field != "ua" {
		return errors.New("rule field must be uri or ua")
	}
	if !wafPatternRe.MatchString(r.Pattern) || strings.TrimSpace(r.Pattern) == "" {
		return errors.New("rule pattern: 2-128 characters of letters, digits, spaces and / . _ - = ? & % : + ~ @ , ! *")
	}
	if len(r.Note) > 100 {
		return errors.New("rule note is too long")
	}
	return nil
}

func (s WAFSite) Validate() error {
	if !ValidDomain(s.Domain) || !ValidID(s.ID) {
		return errors.New("invalid website")
	}
	if s.Mode != "block" && s.Mode != "log" {
		return errors.New("mode must be block or log")
	}
	if s.CC.Enabled && (s.CC.Rate < 1 || s.CC.Rate > 10000 || s.CC.Burst < 0 || s.CC.Burst > 100000) {
		return errors.New("rate limit: 1-10000 requests/second, burst 0-100000")
	}
	if len(s.Rules) > 200 {
		return errors.New("at most 200 custom rules per website")
	}
	for _, r := range s.Rules {
		if err := r.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (c WAFConfig) Validate() error {
	seen := map[string]bool{}
	for _, s := range c.Sites {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("%s: %w", s.Domain, err)
		}
		if seen[s.Domain] {
			return errors.New("duplicate website")
		}
		seen[s.Domain] = true
	}
	for _, l := range [][]string{c.Blacklist, c.Whitelist} {
		if len(l) > 10000 {
			return errors.New("IP lists hold at most 10000 entries")
		}
		for _, ip := range l {
			if !ValidIPOrCIDR(ip) {
				return fmt.Errorf("invalid IP or CIDR: %q", ip)
			}
		}
	}
	for _, cc := range c.Countries {
		if !countryRe.MatchString(cc) {
			return fmt.Errorf("invalid country code %q", cc)
		}
	}
	if a := c.AutoBan; a.Enabled && (a.Threshold < 5 || a.Threshold > 10000 || a.Minutes < 1 || a.Minutes > 43200) {
		return errors.New("auto-ban: threshold 5-10000 blocks per minute, 1-43200 minutes")
	}
	return nil
}

// WAFJob is the payload of waf.sync.
type WAFJob struct {
	Op     string    `json:"op"` // sync | geoip
	Config WAFConfig `json:"config"`
}

// FTP / SFTP accounts. An account is a login that acts as the website's Linux user, locked
// into the website folder: SFTP through OpenSSH (chroot), FTP through Pure-FTPd virtual users.

const FTPRoot = WebRoot // SFTP chroot; each account starts in /<domain>
