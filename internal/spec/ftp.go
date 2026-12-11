package spec

import (
	"errors"
	"regexp"
	"strings"
)

var ftpUserRe = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)

type FTPAccount struct {
	Username string `json:"username"`
	SiteUser string `json:"site_user"`
	Domain   string `json:"domain"`
	SFTP     bool   `json:"sftp"`
	FTP      bool   `json:"ftp"`
}

func (a FTPAccount) Validate() error {
	if !ftpUserRe.MatchString(a.Username) || reserved[a.Username] || strings.HasPrefix(a.Username, "kp") {
		return errors.New("username must be 3-32 lowercase letters, digits or _, start with a letter and not start with kp")
	}
	if !ValidSysUser(a.SiteUser) || !ValidDomain(a.Domain) {
		return errors.New("invalid website")
	}
	if !a.SFTP && !a.FTP {
		return errors.New("enable SFTP, FTP or both")
	}
	return nil
}

// FTPJob creates, re-passwords or deletes one account; All is every account after the change
// (used to rebuild the SSH configuration).
type FTPJob struct {
	Op       string       `json:"op"` // create | password | delete
	Account  FTPAccount   `json:"account"`
	Password string       `json:"password,omitempty"`
	All      []FTPAccount `json:"all"`
}

func (j FTPJob) Validate() error {
	if j.Op != "create" && j.Op != "password" && j.Op != "delete" {
		return errors.New("invalid operation")
	}
	if err := j.Account.Validate(); err != nil {
		return err
	}
	if j.Op != "delete" && !ValidFTPPassword(j.Password) {
		return errors.New("password must be 12-64 characters: letters, digits and !@#%^*_+=.,:~-")
	}
	for _, a := range j.All {
		if err := a.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func ValidFTPPassword(p string) bool { return passRe.MatchString(p) }

// FTPServer configures Pure-FTPd (passive ports, TLS).
type FTPServer struct {
	PassiveFrom int `json:"passive_from"`
	PassiveTo   int `json:"passive_to"`
}

func (f FTPServer) Validate() error {
	if f.PassiveFrom < 1024 || f.PassiveTo > 65535 || f.PassiveTo-f.PassiveFrom < 10 || f.PassiveTo-f.PassiveFrom > 10000 {
		return errors.New("passive ports: a range of 10-10000 ports between 1024 and 65535")
	}
	return nil
}
