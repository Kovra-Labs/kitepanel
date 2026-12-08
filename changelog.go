// Package kitepanel embeds release metadata shared by the binaries.
package kitepanel

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed CHANGELOG.md
var changelogMD string

//go:embed VERSION
var versionFile string

// Version is the MAJOR.MINOR.PATCH in the VERSION file.
func Version() string { return strings.TrimSpace(versionFile) }

type Section struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

type Release struct {
	Version  string    `json:"version"`
	Date     string    `json:"date"`
	Sections []Section `json:"sections"`
}

var releaseRe = regexp.MustCompile(`^## \[(\d+\.\d+\.\d+)\](?: - (\d{4}-\d{2}-\d{2}))?`)

// Changelog parses CHANGELOG.md (Keep a Changelog format), newest first.
func Changelog() []Release {
	var out []Release
	for _, line := range strings.Split(changelogMD, "\n") {
		switch {
		case releaseRe.MatchString(line):
			m := releaseRe.FindStringSubmatch(line)
			out = append(out, Release{Version: m[1], Date: m[2], Sections: []Section{}})
		case len(out) == 0:
		case strings.HasPrefix(line, "### "):
			r := &out[len(out)-1]
			r.Sections = append(r.Sections, Section{Title: strings.TrimSpace(line[4:]), Items: []string{}})
		case strings.HasPrefix(line, "- "):
			r := &out[len(out)-1]
			if n := len(r.Sections); n > 0 {
				r.Sections[n-1].Items = append(r.Sections[n-1].Items, strings.TrimSpace(line[2:]))
			}
		}
	}
	return out
}
