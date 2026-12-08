package agent

import "testing"

func TestSafePath(t *testing.T) {
	for p, ok := range map[string]bool{
		"/opt/kitepanel/runtimes/node/22": true,
		"/usr/local/bin/composer":         true,
		"/opt/kitepanel/":                 false,
		"/opt/kitepanel":                  false,
		"/opt/kitepanel/../../etc":        false,
		"/etc/passwd":                     false,
		"relative/path":                   false,
		"/usr/local/bin":                  false,
	} {
		if safePath(p) != ok {
			t.Errorf("%s: want %v", p, ok)
		}
	}
}

func TestPackageNames(t *testing.T) {
	for p, ok := range map[string]bool{"php8.3-fpm": true, "php8.3-*": true, "containerd.io": true, "-oops": false, "a b": false, "x;rm": false, "$(id)": false} {
		if pkgRe.MatchString(p) != ok {
			t.Errorf("%q: want %v", p, ok)
		}
	}
}

func TestBranchOf(t *testing.T) {
	if b := branchOf([]string{"11.8", "11.4", "10.11"}, "1:11.4.5+maria~ubu2404"); b != "11.4" {
		t.Fatal(b)
	}
	if b := branchOf([]string{"mainline", "stable"}, "1.29.1-1~noble"); b != "mainline" {
		t.Fatal(b)
	}
}

func TestWholeDisk(t *testing.T) {
	for n, ok := range map[string]bool{"sda": true, "sda1": false, "nvme0n1": true, "nvme0n1p2": false, "vdb": true, "loop0": false} {
		if wholeDisk(n) != ok {
			t.Errorf("%s: want %v", n, ok)
		}
	}
}
