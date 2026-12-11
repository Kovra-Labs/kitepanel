package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestAppOptionsInstallsAndRemovesCatalogPackages(t *testing.T) {
	var logged []string
	e := &Executor{DryRun: true, Log: func(s string) { logged = append(logged, s) }}
	if err := e.AppOptions(context.Background(), spec.AppOptions{App: "php", Version: "8.3", Install: []string{"redis", "intl"}, Remove: []string{"xdebug"}}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(logged, "\n")
	for _, want := range []string{"install -y --no-install-recommends php8.3-intl php8.3-redis", "remove -y php8.3-xdebug", "systemctl restart php8.3-fpm"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	for _, bad := range []spec.AppOptions{
		{App: "php", Version: "8.3", Install: []string{"evil; rm -rf /"}},
		{App: "php", Version: "8.3", Install: []string{"notanoption"}},
		{App: "php", Version: "1.0", Install: []string{"redis"}},
		{App: "nginx", Version: "stable", Install: []string{"redis"}},
		{App: "php", Version: "8.3", Install: []string{"redis"}, Remove: []string{"redis"}},
		{App: "php", Version: "8.3"},
	} {
		if e.AppOptions(context.Background(), bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
