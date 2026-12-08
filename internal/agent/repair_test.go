package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestConfigTestAndTail(t *testing.T) {
	cases := map[string][]string{"nginx": {"nginx", "-t"}, "php8.4-fpm": {"php-fpm8.4", "-t"}, "apache2": {"apache2ctl", "configtest"}, "redis-server": nil}
	for svc, want := range cases {
		if got := configTest(svc); !slices.Equal(got, want) {
			t.Errorf("%s: %v", svc, got)
		}
	}
	if got := tail("a\n\nb\nc\n", 2); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("tail %v", got)
	}
	if m := nginxErrFile.FindStringSubmatch(`nginx: [emerg] unknown directive "x" in /etc/nginx/conf.d/kp-a.com.conf:12`); m == nil || m[1] != "/etc/nginx/conf.d/kp-a.com.conf" {
		t.Errorf("nginx error file %v", m)
	}
}

func TestRepairDryRun(t *testing.T) {
	var log []string
	e := NewExecutor(OSInfo{ID: "ubuntu"}, true, func(l string) { log = append(log, l) })
	raw, err := e.Repair(context.Background(), spec.RepairJob{Sites: []spec.Site{{ID: tid(1), User: "kp1", Domain: "a.com", Type: "static", Enabled: true, UploadMB: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	var items []spec.RepairItem
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		t.Fatalf("report %s %v", raw, err)
	}
	var site bool
	for _, it := range items {
		if it.Area == "websites" && it.Name == "a.com" {
			site = true
		}
		if it.Status == "" || it.Name == "" {
			t.Errorf("incomplete item %+v", it)
		}
	}
	if !site || len(log) == 0 {
		t.Fatalf("site not reported / no log: %+v", items)
	}
	if _, err := e.Repair(context.Background(), spec.RepairJob{Sites: []spec.Site{{ID: "x", Domain: "a.com"}}}); err == nil {
		t.Fatal("invalid site accepted")
	}
}
