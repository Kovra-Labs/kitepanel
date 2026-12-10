package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/catalog"
)

func TestParsePolicy(t *testing.T) {
	out := `php8.5-fpm:
  Installed: (none)
  Candidate: 8.5.0-1ubuntu1
  Version table:
     8.5.0-1ubuntu1 500
php8.4-fpm:
  Installed: (none)
  Candidate: (none)
  Version table:
php8.3-cli:amd64:
  Installed: (none)
  Candidate: 8.3.1-1
`
	got := parsePolicy(out)
	if !got["php8.5-fpm"] || got["php8.4-fpm"] || !got["php8.3-cli"] || got["php8.6-fpm"] {
		t.Fatalf("got %v", got)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

// fakeRepos serves package indexes by URL; others are 404. It records the URLs asked for.
func fakeRepos(t *testing.T, idx map[string]string, failing bool) *[]string {
	var asked []string
	old := indexClient
	indexClient = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if failing {
			return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		body, ok := idx[r.URL.String()]
		if !ok {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(gz(body)))}, nil
	})}
	t.Cleanup(func() { indexClient = old })
	return &asked
}

func fakeApt(t *testing.T, have ...string) {
	old := aptCandidates
	aptCandidates = func(_ context.Context, names []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, n := range names {
			out[n] = slices.Contains(have, n)
		}
		return out, nil
	}
	t.Cleanup(func() { aptCandidates = old })
}

func emptyAptRoot(t *testing.T) {
	old := aptRoot
	aptRoot = t.TempDir()
	os.MkdirAll(aptRoot+"/sources.list.d", 0o755)
	t.Cleanup(func() { aptRoot = old })
}

const ondrejResolute = "https://ppa.launchpadcontent.net/ondrej/php/ubuntu/dists/resolute/main/binary-amd64/Packages.gz"

func TestUnavailableVersions(t *testing.T) {
	php := catalog.Default.App("php")
	ubuntu := OSInfo{ID: "ubuntu", Codename: "resolute"}
	emptyAptRoot(t)

	// The reported case: the PPA has no build for this release, Ubuntu itself ships 8.5.
	fakeApt(t, "php8.5-fpm")
	asked := fakeRepos(t, map[string]string{ondrejResolute: "Package: php-common\n\n"}, false)
	out, complete := unavailableVersions(context.Background(), php, ubuntu, "amd64")
	want := slices.DeleteFunc(slices.Clone(php.Versions), func(v string) bool { return v == "8.5" })
	if !complete || !slices.Equal(out, want) {
		t.Fatalf("got %v complete=%v, want %v", out, complete, want)
	}
	if len(*asked) != 1 || (*asked)[0] != ondrejResolute {
		t.Fatalf("the index must be read once, got %v", *asked)
	}

	// Offered by the repository the install would add.
	fakeRepos(t, map[string]string{ondrejResolute: "Package: php8.4-fpm\nVersion: 8.4.1\n\nPackage: php8.3-fpm\n"}, false)
	out, _ = unavailableVersions(context.Background(), php, ubuntu, "amd64")
	if slices.Contains(out, "8.4") || slices.Contains(out, "8.3") || slices.Contains(out, "8.5") || !slices.Contains(out, "8.6") {
		t.Fatalf("got %v", out)
	}

	// An unreadable index proves nothing: keep every version installable, do not cache.
	fakeRepos(t, nil, true)
	out, complete = unavailableVersions(context.Background(), php, ubuntu, "amd64")
	if complete || len(out) != 0 {
		t.Fatalf("got %v complete=%v", out, complete)
	}

	// A repository already set up is covered by apt-cache, not fetched again.
	os.WriteFile(aptRoot+"/sources.list.d/kitepanel-ondrej-php.list", []byte("deb https://ppa.launchpadcontent.net/ondrej/php/ubuntu resolute main\n"), 0o644)
	asked = fakeRepos(t, nil, true)
	out, complete = unavailableVersions(context.Background(), php, ubuntu, "amd64")
	if !complete || len(*asked) != 0 || !slices.Equal(out, want) {
		t.Fatalf("got %v complete=%v asked=%v", out, complete, *asked)
	}

	// Apps with one package for all branches are not checked.
	out, complete = unavailableVersions(context.Background(), catalog.Default.App("nginx"), ubuntu, "amd64")
	if !complete || len(out) != 0 {
		t.Fatalf("nginx: %v", out)
	}
}

func TestCheckInstallable(t *testing.T) {
	php := catalog.Default.App("php")
	var logs []string
	e := NewExecutor(OSInfo{ID: "ubuntu", Codename: "resolute"}, false, func(s string) { logs = append(logs, s) })
	env := catalog.Env{Distro: "ubuntu", Codename: "resolute", Version: "8.6"}

	fakeApt(t)
	err := e.checkInstallable(context.Background(), php, env, []string{"php8.6-fpm", "php8.6-cli"})
	if err == nil || !strings.Contains(err.Error(), "PHP 8.6 is not available for ubuntu resolute") {
		t.Fatalf("got %v", err)
	}

	fakeApt(t, "php8.5-fpm", "php8.5-cli")
	env.Version = "8.5"
	err = e.checkInstallable(context.Background(), php, env, []string{"php8.5-fpm", "php8.5-cli", "php8.5-xdebug"})
	if err == nil || !strings.Contains(err.Error(), "php8.5-xdebug; deselect") {
		t.Fatalf("an option missing: %v", err)
	}
	if err := e.checkInstallable(context.Background(), php, env, []string{"php8.5-fpm", "php8.5-cli"}); err != nil {
		t.Fatal(err)
	}
}
