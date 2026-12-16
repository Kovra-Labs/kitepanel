package agent

import (
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

const maxTerminals = 5

var sessionRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type terminal struct {
	pty *os.File
	cmd *exec.Cmd
	in  chan []byte // keystrokes waiting for the shell
}

// termQueue is how many input messages may wait for a shell that does not read.
const termQueue = 128

// Terminals manages interactive shells (PTY) opened from the panel's Terminal page.
type Terminals struct {
	mu   sync.Mutex
	list map[string]*terminal
}

func NewTerminals() *Terminals { return &Terminals{list: map[string]*terminal{}} }

func openPTY() (*os.File, *os.File, error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(m.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		m.Close()
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	return m, s, nil
}

func setSize(f *os.File, cols, rows int) {
	if cols < 2 || rows < 2 || cols > 1000 || rows > 500 {
		return
	}
	_ = unix.IoctlSetWinsize(int(f.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}

// Open starts a login shell; output goes to onOut until the shell exits, then onExit runs.
func (t *Terminals) Open(o protocol.TermOpen, onOut func([]byte), onExit func()) error {
	session, cols, rows := o.Session, o.Cols, o.Rows
	if !sessionRe.MatchString(session) {
		return errors.New("invalid session")
	}
	if spec.Runtimes(o.Runtimes).Validate() != nil {
		return errors.New("invalid runtime version")
	}
	cred, home, name, err := termUser(o.RunAs)
	if err != nil {
		return err
	}
	dir, err := termDir(o.Dir, home)
	if err != nil {
		return err
	}
	t.mu.Lock()
	if len(t.list) >= maxTerminals {
		t.mu.Unlock()
		return errors.New("too many open terminals")
	}
	if t.list[session] != nil {
		t.mu.Unlock()
		return errors.New("session exists")
	}
	t.list[session] = &terminal{} // reserve
	t.mu.Unlock()

	fail := func(err error) error {
		t.mu.Lock()
		delete(t.list, session)
		t.mu.Unlock()
		return err
	}
	m, s, err := openPTY()
	if err != nil {
		return fail(err)
	}
	setSize(m, cols, rows)

	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-l")
	cmd.Dir = dir
	cmd.Env = []string{"TERM=xterm-256color", "COLORTERM=truecolor", "LANG=C.UTF-8", "HOME=" + home, "USER=" + name, "LOGNAME=" + name,
		"SHELL=" + shell}
	path := runtimePath(o.Runtimes)
	cmd.Env = append(cmd.Env, "PATH="+path, "KITEPANEL_PATH="+path)
	ensureProfilePath()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s, s, s
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0, Credential: cred}
	if cred != nil {
		// The PTY must belong to the website user, or its shell cannot use it.
		_ = s.Chown(int(cred.Uid), int(cred.Gid))
	}
	if err := cmd.Start(); err != nil {
		m.Close()
		s.Close()
		return fail(err)
	}
	s.Close()
	t.mu.Lock()
	in, done := make(chan []byte, termQueue), make(chan struct{})
	t.list[session] = &terminal{pty: m, cmd: cmd, in: in}
	t.mu.Unlock()

	// A write blocks while the program does not read its input, so it has its own goroutine:
	// the caller is the agent's connection loop, which must never wait for a shell.
	go func() {
		for {
			select {
			case b := <-in:
				if _, err := m.Write(b); err != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 16*1024)
		for {
			n, err := m.Read(buf)
			if n > 0 {
				onOut(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				break
			}
		}
		_ = cmd.Wait()
		close(done)
		m.Close()
		t.mu.Lock()
		delete(t.list, session)
		t.mu.Unlock()
		onExit()
	}()
	return nil
}

// termUser resolves the shell's user: the agent's own (root) or a website user (kpN).
func termUser(runAs string) (*syscall.Credential, string, string, error) {
	if runAs == "" {
		home, name := "/root", "root"
		if u, err := user.Current(); err == nil {
			home, name = u.HomeDir, u.Username
		}
		return nil, home, name, nil
	}
	if !spec.ValidSysUser(runAs) {
		return nil, "", "", errors.New("invalid user")
	}
	u, err := user.Lookup(runAs)
	if err != nil {
		return nil, "", "", errors.New("the website user does not exist")
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)
	if uid == 0 || gid == 0 {
		return nil, "", "", errors.New("refusing a privileged user")
	}
	// Only the docker group is kept, when the website was given Docker access.
	groups := []uint32{}
	if g, ok := dockerMember(u); ok {
		groups = append(groups, g)
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}, u.HomeDir, runAs, nil
}

// termDir checks the start folder: an existing absolute directory, else the home folder.
func termDir(dir, home string) (string, error) {
	if dir == "" {
		return home, nil
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsAny(dir, "\x00\n") {
		return "", errors.New("invalid folder")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", errors.New("folder not found: " + dir)
	}
	return dir, nil
}

func (t *Terminals) get(session string) *terminal {
	t.mu.Lock()
	defer t.mu.Unlock()
	if x := t.list[session]; x != nil && x.pty != nil {
		return x
	}
	return nil
}

// Input queues keystrokes; they are dropped while the queue is full, as a real terminal does.
func (t *Terminals) Input(session string, data []byte) {
	if x := t.get(session); x != nil {
		select {
		case x.in <- data:
		default:
		}
	}
}

func (t *Terminals) Resize(session string, cols, rows int) {
	if x := t.get(session); x != nil {
		setSize(x.pty, cols, rows)
	}
}

// Close hangs up the shell's process group.
func (t *Terminals) Close(session string) {
	if x := t.get(session); x != nil && x.cmd.Process != nil {
		_ = syscall.Kill(-x.cmd.Process.Pid, syscall.SIGHUP)
		_ = x.cmd.Process.Kill()
	}
}

func (t *Terminals) CloseAll() {
	t.mu.Lock()
	ids := make([]string, 0, len(t.list))
	for id := range t.list {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	for _, id := range ids {
		t.Close(id)
	}
}
