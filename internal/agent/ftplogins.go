package agent

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// ftpLogin keeps a website's SFTP/FTP login in a full backup, password hash included, so
// a restore brings it back working.
type ftpLogin struct {
	Name   string `json:"name"`
	Shadow string `json:"shadow,omitempty"` // SFTP: password hash from /etc/shadow
	Pure   string `json:"pure,omitempty"`   // FTP: the account's line in pureftpd.passwd
}

// Files read and written here (variables for tests).
var (
	passwdFile = "/etc/passwd"
	shadowFile = "/etc/shadow"
	pureFile   = purePasswd
)

var shadowHashRe = regexp.MustCompile(`^[A-Za-z0-9./$*!=+-]{0,512}$`)

func readLines(p string) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

// sftpUsers lists the SFTP logins KitePanel made, by name: domain.
func sftpUsers() map[string]string {
	out := map[string]string{}
	for _, l := range readLines(passwdFile) {
		f := strings.Split(l, ":")
		if len(f) >= 7 && strings.HasPrefix(f[4], ftpGecos+" ") {
			out[f[0]] = strings.TrimPrefix(f[4], ftpGecos+" ")
		}
	}
	return out
}

// captureLogins returns the SFTP and FTP logins of one website.
func captureLogins(domain string) []ftpLogin {
	by := map[string]*ftpLogin{}
	get := func(n string) *ftpLogin {
		if by[n] == nil {
			by[n] = &ftpLogin{Name: n}
		}
		return by[n]
	}
	shadow := map[string]string{}
	for _, l := range readLines(shadowFile) {
		if f := strings.Split(l, ":"); len(f) >= 2 {
			shadow[f[0]] = f[1]
		}
	}
	for n, d := range sftpUsers() {
		if d == domain {
			get(n).Shadow = shadow[n]
		}
	}
	home := spec.SiteBase(domain) + "/./"
	for _, l := range readLines(pureFile) {
		if f := strings.Split(l, ":"); len(f) >= 6 && f[5] == home {
			get(f[0]).Pure = l
		}
	}
	out := make([]ftpLogin, 0, len(by))
	for _, l := range by {
		out = append(out, *l)
	}
	slices.SortFunc(out, func(a, b ftpLogin) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// restoreLogins recreates a restored website's logins with its (possibly new) UID.
// Logins that still exist only get the new UID; nothing outside KitePanel's is touched.
func (e *Executor) restoreLogins(ctx context.Context, s spec.FullSite, logins []ftpLogin) (sftp bool, err error) {
	if len(logins) == 0 || e.DryRun {
		return false, nil
	}
	u, err := user.Lookup(s.User)
	if err != nil {
		return false, err
	}
	base := spec.SiteBase(s.Domain)
	pureChanged := false
	var errs []error
	for _, l := range logins {
		if (spec.FTPAccount{Username: l.Name, SiteUser: s.User, Domain: s.Domain, SFTP: true}).Validate() != nil {
			errs = append(errs, errors.New("invalid login "+l.Name))
			continue
		}
		if l.Shadow != "" && shadowHashRe.MatchString(l.Shadow) {
			if _, err := user.Lookup(l.Name); err != nil {
				if err := e.cmd(ctx, "useradd", "-o", "-u", u.Uid, "-g", u.Gid, "-M", "-d", base, "-s", "/usr/sbin/nologin", "-c", ftpGecos+" "+s.Domain, l.Name); err != nil {
					errs = append(errs, errors.New("SFTP login "+l.Name+" not restored"))
				} else if err := e.runInput(ctx, l.Name+":"+l.Shadow+"\n", "chpasswd", "-e"); err != nil {
					errs = append(errs, errors.New("SFTP password of "+l.Name+" not restored"))
				}
			} else if e.checkOwnedUser(l.Name) == nil {
				_ = e.cmd(ctx, "usermod", "-o", "-u", u.Uid, "-g", u.Gid, l.Name)
			}
			sftp = true
		}
		if l.Pure != "" {
			if !haveCmd("pure-pw") {
				errs = append(errs, errors.New("FTP login "+l.Name+" needs Pure-FTPd: install it, then restore again"))
				continue
			}
			if pureUserExists(ctx, l.Name) {
				_ = e.cmd(ctx, "pure-pw", "usermod", l.Name, "-u", u.Uid, "-g", u.Gid, "-d", base, "-f", pureFile)
				pureChanged = true
				continue
			}
			f := strings.Split(l.Pure, ":")
			if len(f) < 6 || f[0] != l.Name || strings.ContainsAny(l.Pure, "\r\n") {
				errs = append(errs, errors.New("FTP login "+l.Name+" is damaged"))
				continue
			}
			f[2], f[3], f[5] = u.Uid, u.Gid, base+"/./"
			fh, err := os.OpenFile(pureFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
			if err == nil {
				_, err = fh.WriteString(strings.Join(f, ":") + "\n")
				fh.Close()
			}
			if err != nil {
				errs = append(errs, errors.New("FTP login "+l.Name+" not restored"))
				continue
			}
			e.Log("restored FTP login " + l.Name)
			pureChanged = true
		}
	}
	if pureChanged {
		_ = e.cmd(ctx, "pure-pw", "mkdb", purePDB, "-f", pureFile)
	}
	return sftp, errors.Join(errs...)
}

// syncSFTPFromSystem rebuilds the SFTP Match blocks from the logins on the server.
func (e *Executor) syncSFTPFromSystem(ctx context.Context) error {
	var all []spec.FTPAccount
	for n, d := range sftpUsers() {
		all = append(all, spec.FTPAccount{Username: n, Domain: d, SFTP: true})
	}
	return e.syncSFTPConfig(ctx, all)
}
