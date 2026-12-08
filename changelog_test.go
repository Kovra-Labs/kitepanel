package kitepanel

import (
	"regexp"
	"testing"
)

// The VERSION file and the top CHANGELOG entry must always agree.
func TestVersionMatchesChangelog(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(Version()) {
		t.Fatalf("VERSION %q is not MAJOR.MINOR.PATCH", Version())
	}
	cl := Changelog()
	if len(cl) == 0 || cl[0].Version != Version() {
		t.Fatalf("CHANGELOG top entry %v does not match VERSION %s", cl[0].Version, Version())
	}
	if cl[0].Date == "" {
		t.Error("the latest release needs a date")
	}
	for _, r := range cl {
		if len(r.Sections) == 0 {
			t.Errorf("release %s has no sections", r.Version)
		}
	}
}
