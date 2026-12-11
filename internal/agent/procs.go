package agent

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
)

type procInfo struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	User    string  `json:"user"`
	Name    string  `json:"name"`
	Command string  `json:"command"`
	State   string  `json:"state"`
	CPU     float64 `json:"cpu"` // percent of one core over the sample
	MemRSS  int64   `json:"mem_rss"`
	MemPct  float64 `json:"mem_pct"`
	Threads int     `json:"threads"`
	Start   int64   `json:"start"` // unix seconds
	Kernel  bool    `json:"kernel"`
}

type procSample struct {
	info  procInfo
	ticks uint64 // utime + stime
}

const clockTicks = 100 // USER_HZ on Linux

// readStat parses /proc/<pid>/stat; the command name may contain spaces and parentheses.
func readStat(pid int) (procSample, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return procSample{}, false
	}
	s := string(b)
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return procSample{}, false
	}
	f := strings.Fields(s[close+1:])
	if len(f) < 22 {
		return procSample{}, false
	}
	var p procSample
	p.info.PID = pid
	p.info.Name = s[open+1 : close]
	p.info.State = f[0]
	p.info.PPID, _ = strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	p.ticks = ut + st
	p.info.Threads, _ = strconv.Atoi(f[17])
	startTicks, _ := strconv.ParseUint(f[19], 10, 64)
	rssPages, _ := strconv.ParseInt(f[21], 10, 64)
	p.info.MemRSS = rssPages * int64(os.Getpagesize())
	p.info.Start = bootTime() + int64(startTicks/clockTicks)
	return p, true
}

func bootTime() int64 {
	b, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

func procPIDs() []int {
	ents, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 {
			out = append(out, pid)
		}
	}
	return out
}

func procOwner(pid int, cache map[uint32]string) string {
	fi, err := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid)))
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	if n, ok := cache[st.Uid]; ok {
		return n
	}
	n := strconv.Itoa(int(st.Uid))
	if u, err := user.LookupId(n); err == nil {
		n = u.Username
	}
	cache[st.Uid] = n
	return n
}

// secretFlagRe matches a flag whose name mentions a secret, with an optional "=value".
var secretFlagRe = regexp.MustCompile(`(?i)^--?[a-z0-9_-]*(?:password|passwd|secret|token|apikey|api-key|api_key)[a-z0-9_-]*(=)?`)

// procCmdline is the command line, with secrets in arguments masked.
func procCmdline(pid int) string {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil || len(b) == 0 {
		return ""
	}
	args := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-p") && len(a) > 2 && strings.Contains(filepath.Base(args[0]), "mysql") {
			args[i] = "-p***" // mysql -pSECRET
			continue
		}
		if m := secretFlagRe.FindStringSubmatchIndex(a); m != nil {
			if m[2] >= 0 { // --password=value
				args[i] = a[:m[3]] + "***"
			} else if i+1 < len(args) { // --password value
				args[i+1] = "***"
				i++
			}
			continue
		}
	}
	out := strings.Join(args, " ")
	if len(out) > 500 {
		out = out[:500] + "…"
	}
	return out
}

// listProcs samples CPU over a short window and returns processes sorted by sort ("cpu" or "mem").
func listProcs(ctx context.Context, sortBy string, limit int) ([]procInfo, error) {
	first := map[int]uint64{}
	for _, pid := range procPIDs() {
		if p, ok := readStat(pid); ok {
			first[pid] = p.ticks
		}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(500 * time.Millisecond):
	}
	memTotal := readMeminfo()["MemTotal"]
	owners := map[uint32]string{}
	var out []procInfo
	for _, pid := range procPIDs() {
		p, ok := readStat(pid)
		if !ok {
			continue
		}
		if prev, ok := first[pid]; ok && p.ticks >= prev {
			p.info.CPU = float64(p.ticks-prev) / clockTicks / 0.5 * 100
		}
		if memTotal > 0 {
			p.info.MemPct = float64(p.info.MemRSS) * 100 / float64(memTotal)
		}
		p.info.User = procOwner(pid, owners)
		p.info.Command = procCmdline(pid)
		p.info.Kernel = p.info.Command == "" && (p.info.PPID == 2 || pid == 2)
		out = append(out, p.info)
	}
	sort.Slice(out, func(i, j int) bool {
		if sortBy == "mem" {
			return out[i].MemRSS > out[j].MemRSS
		}
		if out[i].CPU != out[j].CPU {
			return out[i].CPU > out[j].CPU
		}
		return out[i].MemRSS > out[j].MemRSS
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type procReq struct {
	Sort   string `json:"sort"`
	Limit  int    `json:"limit"`
	PID    int    `json:"pid"`
	Signal string `json:"signal"` // TERM | KILL
}

func (r *RPC) processes(ctx context.Context, req protocol.Request) (any, error) {
	var q procReq
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if q.Sort != "mem" {
		q.Sort = "cpu"
	}
	if q.Limit < 1 || q.Limit > 200 {
		q.Limit = 50
	}
	list, err := listProcs(ctx, q.Sort, q.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"processes": list, "total": len(procPIDs())}, nil
}

// protectedProc refuses signals that would take the server or KitePanel down.
func protectedProc(pid int, p procInfo) string {
	switch {
	case pid <= 2:
		return "this process cannot be stopped"
	case pid == os.Getpid() || pid == os.Getppid():
		return "the KitePanel agent cannot be stopped from here"
	case p.Kernel:
		return "kernel threads cannot be stopped"
	case p.Name == "kitepanel" || p.Name == "kite-agent" || p.Name == "systemd" || p.Name == "systemd-journal" || p.Name == "sshd" || p.Name == "dbus-daemon":
		return p.Name + " is protected: stop it with systemctl if you must"
	}
	return ""
}

func (r *RPC) processKill(_ context.Context, req protocol.Request) (any, error) {
	var q procReq
	if err := params(req, &q); err != nil {
		return nil, err
	}
	sig := syscall.SIGTERM
	switch q.Signal {
	case "", "TERM":
	case "KILL":
		sig = syscall.SIGKILL
	default:
		return nil, userErr("invalid signal")
	}
	p, ok := readStat(q.PID)
	if q.PID <= 0 || !ok {
		return nil, userErr("process not found")
	}
	p.info.Command = procCmdline(q.PID)
	p.info.Kernel = p.info.Command == "" && p.info.PPID == 2
	if msg := protectedProc(q.PID, p.info); msg != "" {
		return nil, userErr(msg)
	}
	if r.DryRun {
		return map[string]any{"ok": true, "dry_run": true}, nil
	}
	if err := syscall.Kill(q.PID, sig); err != nil {
		return nil, userErr("could not signal the process: " + err.Error())
	}
	return map[string]any{"ok": true, "name": p.info.Name}, nil
}
