package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// gitKeyRoot is spec.GitKeyRoot; tests point it elsewhere.
var gitKeyRoot = spec.GitKeyRoot

func gitKeyDir(domain string) string { return filepath.Join(gitKeyRoot, domain) }

// prepKeyDir makes the website's key folder (root-owned parents, owned by the website user).
func prepKeyDir(dir string, cred *syscall.Credential) error {
	if err := os.MkdirAll(gitKeyRoot, 0o711); err != nil {
		return err
	}
	_ = os.Chmod(gitKeyRoot, 0o711)
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return errors.New("the deploy key folder is not a folder")
	}
	return os.Lchown(dir, int(cred.Uid), int(cred.Gid))
}

// ensureDeployKey creates the website's SSH key (owned by its user, outside the website folder).
func ensureDeployKey(ctx context.Context, domain, siteUser string) (string, error) {
	dir := gitKeyDir(domain)
	key := dir + "/id_ed25519"
	if pub, err := readPublicKey(key + ".pub"); err == nil {
		return pub, nil
	}
	cred, err := userCred(siteUser)
	if err != nil {
		return "", err
	}
	if err := prepKeyDir(dir, cred); err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "kitepanel-deploy@"+domain, "-f", key)
	c.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	c.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir}
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("ssh-keygen failed: %s", strings.TrimSpace(string(out)))
	}
	return readPublicKey(key + ".pub")
}

// readPublicKey reads a key file the website user owns without following links, and only
// returns it if it looks like an SSH public key, so it cannot be used to read other files.
func readPublicKey(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("invalid key file")
	}
	b := make([]byte, 1024)
	n, _ := f.Read(b)
	pub := strings.TrimSpace(string(b[:n]))
	if !strings.HasPrefix(pub, "ssh-ed25519 ") || strings.ContainsAny(pub, "\n\r") {
		return "", errors.New("invalid key file")
	}
	return pub, nil
}

// gitEnv runs git without prompts, over https or ssh only, with the website's deploy key.
func gitEnv(domain string) []string {
	dir := gitKeyDir(domain)
	return []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + dir,
		"LANG=C.UTF-8",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=https:ssh",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_SSH_COMMAND=ssh -i " + dir + "/id_ed25519 -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + dir + "/known_hosts",
	}
}

// commandEnv is what the command after a pull gets on a non-app website: the runtimes its
// terminal has (the website's PHP version, Node.js from the App Store…) and a writable HOME
// for composer and npm caches.
func commandEnv(s spec.Site, rt spec.Runtimes) []string {
	return []string{
		"PATH=" + runtimePath(rt),
		"HOME=" + spec.SiteDataDir(s.Domain, s.Flat),
		"USER=" + s.User,
		"LANG=C.UTF-8",
		"GIT_TERMINAL_PROMPT=0",
	}
}

// GitDeploy fetches the branch into the deploy folder and runs the command, all as the
// website user. Files that are not in the repository (uploads, .env) are left alone.
func (e *Executor) GitDeploy(ctx context.Context, g spec.GitDeploy) error {
	if err := g.Validate(); err != nil {
		return err
	}
	s := g.Site
	p := SitePathsFor(s)
	target := p.Base
	if g.Dir != "." {
		target = p.Base + "/" + g.Dir
	}
	e.Log(fmt.Sprintf("deploy %s (%s) into %s", g.Repo, g.Branch, target))
	if e.DryRun {
		return nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		if err := e.cmd(ctx, "apt-get", "install", "-y", "-q", "git"); err != nil {
			return errors.New("git is not installed and could not be installed")
		}
	}
	cred, err := userCred(s.User)
	if err != nil {
		return err
	}
	if spec.GitSSH(g.Repo) {
		if _, err := ensureDeployKey(ctx, s.Domain, s.User); err != nil {
			return err
		}
	} else if err := prepKeyDir(gitKeyDir(s.Domain), cred); err != nil {
		return err
	}
	// The folder is created as the website user, so a link planted there cannot redirect it.
	if err := e.cmdEnvAs(ctx, gitEnv(s.Domain), cred, "mkdir", "-p", "--", target); err != nil {
		return errors.New("could not create the deploy folder")
	}
	git := func(args ...string) error {
		e.Log("$ git " + strings.Join(args, " "))
		return e.cmdEnvAs(ctx, gitEnv(s.Domain), cred, "git", append([]string{"-C", target}, args...)...)
	}
	if !fileExists(target + "/.git") {
		if err := git("init", "-q"); err != nil {
			return errors.New("git init failed")
		}
	}
	// set-url fails when there is no remote yet; add it then.
	if git("remote", "set-url", "origin", "--", g.Repo) != nil {
		if err := git("remote", "add", "origin", "--", g.Repo); err != nil {
			return errors.New("could not set the repository")
		}
	}
	if err := git("fetch", "--depth", "1", "--no-tags", "origin", "--", "refs/heads/"+g.Branch); err != nil {
		return errors.New("could not fetch the branch: check the address, the branch and that the deploy key is added to the repository")
	}
	if err := git("reset", "--hard", "-q", "FETCH_HEAD"); err != nil {
		return errors.New("could not update the files")
	}
	_ = git("submodule", "update", "--init", "--recursive", "--depth", "1")
	// Shows which commit is now live in the job log.
	e.Log("commit now in place:")
	_ = e.cmdEnvAs(ctx, gitEnv(s.Domain), cred, "git", "-C", target, "log", "-1", "--format=%h %s (%an, %cr)")
	if g.Command != "" {
		env := commandEnv(s, g.Runtimes)
		if s.IsApp() {
			env = appEnv(s)
			for k, v := range s.Env {
				env = append(env, k+"="+v)
			}
		}
		e.Log("$ (as " + s.User + ") " + g.Command)
		if err := e.cmdEnvAs(ctx, env, cred, "/bin/sh", "-c", "cd "+strconv.Quote(target)+" && "+g.Command); err != nil {
			return errors.New("the deploy command failed (see log)")
		}
	}
	if s.IsApp() && s.Enabled {
		if err := e.cmd(ctx, "systemctl", "try-restart", appUnitName(s.Domain)); err != nil {
			e.Log("could not restart the app: " + err.Error())
		}
	}
	e.Log("deploy finished")
	return nil
}

// removeDeployKey deletes the website's deploy key with the website.
func (e *Executor) removeDeployKey(domain string) {
	if spec.ValidDomain(domain) {
		_ = e.removeAll(gitKeyDir(domain))
	}
}

// deployKey returns (and creates on first use) the website's public deploy key.
func (r *RPC) deployKey(ctx context.Context, req protocol.Request) (any, error) {
	var q struct {
		Domain string `json:"domain"`
		User   string `json:"user"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if !spec.ValidDomain(q.Domain) || !spec.ValidSysUser(q.User) {
		return nil, errors.New("invalid website")
	}
	if r.DryRun {
		return map[string]string{"key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDRYRUNEXAMPLE kitepanel-deploy@" + q.Domain}, nil
	}
	pub, err := ensureDeployKey(ctx, q.Domain, q.User)
	if err != nil {
		return nil, userErr(err.Error())
	}
	return map[string]string{"key": pub}, nil
}
