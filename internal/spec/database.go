package spec

import (
	"errors"
)

// Database

type Database struct {
	Engine   string `json:"engine"` // mysql (MariaDB/MySQL) | postgresql
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
}

func ValidIdent(s string) bool { return identRe.MatchString(s) }

func ValidDBPassword(p string) bool { return passRe.MatchString(p) }

// Validate checks the database spec; the password is required unless needPassword is false.
func (d *Database) Validate(needPassword bool) error {
	if d.Engine != "mysql" && d.Engine != "postgresql" {
		return errors.New("engine must be mysql or postgresql")
	}
	if !ValidIdent(d.Name) || !ValidIdent(d.User) {
		return errors.New("names must be 2-32 lowercase letters, digits or _ and start with a letter")
	}
	if reserved[d.Name] || reserved[d.User] {
		return errors.New("that name is reserved")
	}
	if needPassword && !ValidDBPassword(d.Password) {
		return errors.New("password must be 12-64 characters: letters, digits and !@#%^*_+=.,:~-")
	}
	return nil
}

var reserved = map[string]bool{"mysql": true, "information_schema": true, "performance_schema": true, "sys": true,
	"root": true, "postgres": true, "template0": true, "template1": true, "admin": true, "debian-sys-maint": true}
