package agent

import (
	"os"
	"testing"
)

func TestAptRepoDefined(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/sources.list.d", 0o755)
	const ours = "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu resolute stable"
	uri, suite := aptLineRepo(ours)
	if uri != "https://download.docker.com/linux/ubuntu" || suite != "resolute" {
		t.Fatalf("parsed %q %q", uri, suite)
	}
	own := root + "/sources.list.d/kitepanel-docker.list"
	os.WriteFile(own, []byte(ours+"\n"), 0o644)
	if f := aptRepoDefined(root, uri, suite, own); f != "" {
		t.Fatalf("our own file must not count: %s", f)
	}
	// Set up by hand with another key (the reported conflict).
	os.WriteFile(root+"/sources.list.d/docker.list", []byte("# hand made\ndeb [arch=amd64 signed-by=/usr/share/keyrings/docker-archive-keyring.gpg] https://download.docker.com/linux/ubuntu/ resolute stable\n"), 0o644)
	if f := aptRepoDefined(root, uri, suite, own); f != root+"/sources.list.d/docker.list" {
		t.Fatalf("hand-made source not found: %q", f)
	}
	// Another release, a commented line and a disabled deb822 entry do not count.
	os.WriteFile(root+"/sources.list.d/docker.list", []byte("deb https://download.docker.com/linux/ubuntu noble stable\n# deb https://download.docker.com/linux/ubuntu resolute stable\n"), 0o644)
	os.WriteFile(root+"/sources.list.d/docker.sources", []byte("Types: deb\nURIs: https://download.docker.com/linux/ubuntu\nSuites: resolute\nEnabled: no\n"), 0o644)
	if f := aptRepoDefined(root, uri, suite, own); f != "" {
		t.Fatalf("unexpected match %q", f)
	}
	os.WriteFile(root+"/sources.list.d/docker.sources", []byte("Types: deb\nURIs: https://download.docker.com/linux/ubuntu/\nSuites: resolute\nComponents: stable\nSigned-By: /etc/apt/keyrings/docker.gpg\n"), 0o644)
	if f := aptRepoDefined(root, uri, suite, own); f != root+"/sources.list.d/docker.sources" {
		t.Fatalf("deb822 source not found: %q", f)
	}
}
