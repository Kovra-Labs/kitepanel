package spec

import "testing"

func TestDockerValidation(t *testing.T) {
	for _, ok := range []string{"nginx", "nginx:1.27-alpine", "ghcr.io/owner/app:v1.2", "localhost:5000/x/y:latest", "louislam/uptime-kuma:1",
		"redis@sha256:" + "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"} {
		if !ValidImageRef(ok) {
			t.Errorf("rejected %q", ok)
		}
	}
	for _, bad := range []string{"", "-rm", "--privileged", "nginx;rm -rf /", "nginx latest", "Nginx", "a:b:c", "nginx:$(id)", "../x"} {
		if ValidImageRef(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"", "-p", "../etc", "A", "a b", "a/b"} {
		if ValidComposeName(bad) {
			t.Errorf("project %q accepted", bad)
		}
	}
	for _, bad := range []string{"", "-f", "../x", "a/b", "a?b"} {
		if ValidDockerID(bad) {
			t.Errorf("id %q accepted", bad)
		}
	}
	if (DockerJob{Op: "shell"}).Validate() == nil || (DockerJob{Op: "compose_delete", Project: "--x"}).Validate() == nil ||
		(DockerJob{Op: "compose_up", Project: "web"}).Validate() == nil || (DockerJob{Op: "pull"}).Validate() == nil {
		t.Error("bad job accepted")
	}
}
