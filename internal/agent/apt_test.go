package agent

import (
	"context"
	"strings"
	"testing"
)

// apt-get must never stop at a dpkg conffile prompt: the agent has no terminal to answer it.
func TestAptGetKeepsExistingConfig(t *testing.T) {
	var logged []string
	e := &Executor{DryRun: true, Log: func(s string) { logged = append(logged, s) }}
	if err := e.cmd(context.Background(), "apt-get", "install", "-y", "nginx"); err != nil {
		t.Fatal(err)
	}
	want := "$ apt-get -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confmiss install -y nginx"
	if len(logged) != 1 || logged[0] != want {
		t.Fatalf("got %q, want %q", logged, want)
	}
	logged = nil
	_ = e.cmd(context.Background(), "systemctl", "restart", "nginx")
	if strings.Contains(logged[0], "Dpkg::Options") {
		t.Fatalf("dpkg options added to a non-apt command: %q", logged[0])
	}
}
