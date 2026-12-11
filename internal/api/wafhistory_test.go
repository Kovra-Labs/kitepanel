package api

import (
	"context"
	"errors"
	"testing"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/store"
)

// fakeLogs plays the agent: a live file and rotated copies, each a list of events (one per line).
type fakeLogs struct {
	live   uint64
	files  map[uint64][]protocol.WAFIngestEvent // by inode
	order  []uint64                             // rotated copies: .1, .2.gz …
	page   int
	failAt int // fail the nth call (simulated restart)
	calls  int
}

func (f *fakeLogs) call(_ context.Context, q protocol.WAFIngestReq) (*protocol.WAFIngest, error) {
	if f.calls++; f.failAt > 0 && f.calls == f.failAt {
		return nil, errors.New("agent went away")
	}
	if q.File == 0 {
		evs := f.files[f.live]
		off := int(q.Offset)
		if q.Inode != f.live {
			off = 0
		}
		end := min(off+f.page, len(evs))
		return &protocol.WAFIngest{Exists: true, Inode: f.live, Offset: int64(end), More: end < len(evs), Events: evs[off:end]}, nil
	}
	if q.File > len(f.order) {
		return &protocol.WAFIngest{}, nil
	}
	ino := f.order[q.File-1]
	if q.Inode != 0 && q.Inode != ino {
		return &protocol.WAFIngest{Exists: true, Inode: ino}, nil
	}
	evs := f.files[ino]
	end := min(q.Skip+f.page, len(evs))
	return &protocol.WAFIngest{Exists: true, Inode: ino, Lines: end, More: end < len(evs), Events: evs[q.Skip:end]}, nil
}

func evs(n int, t0 int64) []protocol.WAFIngestEvent {
	out := make([]protocol.WAFIngestEvent, n)
	for i := range out {
		out[i] = protocol.WAFIngestEvent{T: t0 + int64(i)*60, IP: "198.51.100.1", Rule: "sqli", Hits: 1}
	}
	return out
}

func countEvents(t *testing.T, st *store.Store) int {
	t.Helper()
	_, n, _, err := st.ListWAFEvents(context.Background(), store.WAFEventFilter{Sites: []string{"a.test"}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWAFHistoryFollowImportAndResume(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	f := &fakeLogs{live: 10, page: 3, order: []uint64{11, 12},
		files: map[uint64][]protocol.WAFIngestEvent{10: evs(5, 3_000_000), 11: evs(7, 2_000_000), 12: evs(4, 1_000_000)}}
	s := &Server{store: st}
	s.wafHist.agent = f.call
	l := wafLog{"a.test", "waf"}

	// The live file is followed in chunks until it is read to the end.
	if changed, err := s.followWAFLog(ctx, l); err != nil || !changed || countEvents(t, st) != 5 {
		t.Fatalf("follow: %v %v, %d events", changed, err, countEvents(t, st))
	}
	if changed, _ := s.followWAFLog(ctx, l); changed {
		t.Fatal("a second pass added the same lines again")
	}
	// The import dies halfway through .1 (third call); the next run resumes without counting twice.
	cur, _ := st.WAFCursor(ctx, l.domain, l.kind)
	f.failAt, f.calls = 3, 0
	if ok, _ := s.importWAFLog(ctx, l, cur.Inode); ok {
		t.Fatal("import claimed success after the agent failed")
	}
	f.failAt = 0
	if ok, _ := s.importWAFLog(ctx, l, cur.Inode); !ok {
		t.Fatal("import did not finish")
	}
	if n := countEvents(t, st); n != 5+7+4 {
		t.Fatalf("after import: %d events, want 16", n)
	}
	// A finished copy is never read again.
	if _, added := s.importWAFLog(ctx, l, cur.Inode); added || countEvents(t, st) != 16 {
		t.Fatal("re-import added data")
	}
	// logrotate: the live file becomes .1, older ones move up; new lines go to a new live file.
	f.files[10] = append(f.files[10], evs(2, 3_100_000)...)
	f.order = []uint64{10, 11, 12}
	f.files[20], f.live = evs(1, 3_200_000), 20
	// The fake does not finish the old file after a rotation (the agent does); new lines still count once.
	s.followWAFLog(ctx, l)
	if n := countEvents(t, st); n != 17 {
		t.Fatalf("after rotation: %d events, want 17", n)
	}
	// .1 is now the formerly followed file: an import after a restart (following 20 by then) must skip it.
	if _, added := s.importWAFLog(ctx, l, 20); added || countEvents(t, st) != 17 {
		t.Fatal("import read the followed file")
	}
}

func TestLogRetentionSetting(t *testing.T) {
	for v, ok := range map[string]bool{"7": true, "31": true, "366": true, "6": false, "367": false, "x": false, "": false} {
		if validateSetting("log_retention_days", v) != ok {
			t.Errorf("%q: want %v", v, ok)
		}
	}
	st, _ := store.Open(t.TempDir())
	defer st.Close()
	s := &Server{store: st}
	s.logRetentionDone(context.Background(), &store.Job{Params: `{"title":"x","days":366}`})
	if kv, _ := st.Settings(context.Background()); kv[logRetentionApplied] != "366" {
		t.Fatalf("applied = %q", kv[logRetentionApplied])
	}
}
