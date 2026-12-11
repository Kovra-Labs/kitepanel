package spec

import (
	"errors"
	"regexp"
	"strings"
)

// Git deploy: a website's files come from a Git repository, pulled as the website's user.
const (
	ActionGitDeploy = "site.git_deploy"
	// GitKeyRoot holds one SSH deploy key per website, owned by the website user. Its parents
	// are root-owned: never under the panel's data folder, which the panel user could swap.
	GitKeyRoot = "/var/lib/kite-agent/deploy-keys"
)

type GitDeploy struct {
	Site    Site   `json:"site"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Dir     string `json:"dir"`               // folder in the website folder that holds the checkout ("." = the folder itself)
	Command string `json:"command,omitempty"` // runs after each pull, in Dir, as the website user
	// Runtimes the command finds first in PATH (the website's PHP, Node.js…), like its terminal.
	Runtimes Runtimes `json:"runtimes,omitempty"`
}

var (
	// https without credentials, or SSH (scp style or ssh://). Nothing that git could read as an option.
	gitHTTPSRe  = regexp.MustCompile(`^https://[A-Za-z0-9][A-Za-z0-9.-]{0,252}(:[0-9]{1,5})?/[A-Za-z0-9._~/-]{1,300}$`)
	gitSCPRe    = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.-]{0,31}@[A-Za-z0-9][A-Za-z0-9.-]{0,252}:[A-Za-z0-9._~/-]{1,300}$`)
	gitSSHRe    = regexp.MustCompile(`^ssh://[a-z0-9_][a-z0-9_.-]{0,31}@[A-Za-z0-9][A-Za-z0-9.-]{0,252}(:[0-9]{1,5})?/[A-Za-z0-9._~/-]{1,300}$`)
	gitBranchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)
)

// ValidGitRepo accepts https and SSH repository addresses only.
func ValidGitRepo(r string) bool {
	return (gitHTTPSRe.MatchString(r) || gitSCPRe.MatchString(r) || gitSSHRe.MatchString(r)) && !strings.Contains(r, "/../")
}

// GitSSH reports whether the repository is reached over SSH (and so needs the deploy key).
func GitSSH(r string) bool { return !strings.HasPrefix(r, "https://") }

func ValidGitBranch(b string) bool {
	return gitBranchRe.MatchString(b) && !strings.HasPrefix(b, "-") && !strings.HasPrefix(b, "/") &&
		!strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".lock") && !strings.Contains(b, "..") && !strings.Contains(b, "//")
}

func (g *GitDeploy) Validate() error {
	g.Site.Normalize()
	if err := g.Site.Validate(); err != nil {
		return err
	}
	if g.Site.IsCompose() {
		return errors.New("Docker Compose websites cannot use Git deploy")
	}
	if !ValidGitRepo(g.Repo) {
		return errors.New("invalid repository: use https://host/owner/repo.git or git@host:owner/repo.git")
	}
	if !ValidGitBranch(g.Branch) {
		return errors.New("invalid branch name")
	}
	if g.Dir == "" {
		g.Dir = "."
	}
	if err := ValidDocRoot(g.Dir); err != nil {
		return errors.New("invalid deploy folder")
	}
	if g.Command != "" && !ValidCommand(g.Command) {
		return errors.New("the command must be one line of at most 1000 characters")
	}
	if err := g.Runtimes.Validate(); err != nil {
		return err
	}
	return nil
}
