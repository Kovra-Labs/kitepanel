package spec

import (
	"errors"
	"regexp"
	"strings"
)

// ComposeRoot holds one folder per Compose project managed by the panel.
const ComposeRoot = "/opt/kitepanel/compose"

var (
	composeNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	// image[:tag][@digest] with an optional registry host; no spaces or shell characters.
	imageRefRe = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)
	dockerIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

func ValidComposeName(n string) bool { return composeNameRe.MatchString(n) }
func ValidImageRef(r string) bool    { return len(r) <= 255 && imageRefRe.MatchString(r) }

// ValidDockerID accepts container/image/volume/network ids and names.
func ValidDockerID(id string) bool {
	return dockerIDRe.MatchString(id) || (strings.HasPrefix(id, "sha256:") && len(id) == 71 && dockerIDRe.MatchString(id[7:]))
}

// DockerJob is the payload of docker.job: long-running Docker work.
// The Docker page only monitors and deletes: containers are run by Docker Compose websites.
type DockerJob struct {
	Op      string `json:"op"`                // compose_delete | prune
	Project string `json:"project,omitempty"` // compose_delete
	Volumes bool   `json:"volumes,omitempty"` // also remove volumes
}

func (j DockerJob) Validate() error {
	switch j.Op {
	case "compose_delete":
		if !ValidComposeName(j.Project) {
			return errors.New("invalid project name")
		}
	case "prune":
	default:
		return errors.New("unknown docker operation")
	}
	return nil
}

// Security (firewall, SSH, Fail2ban)
