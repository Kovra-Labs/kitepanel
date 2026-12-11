package updater

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.1.9", 1}, {"v1.2.0", "1.2.0", 0}, {"1.2.0-beta.1", "1.2.0", -1}, {"1.10.0", "1.9.0", 1}, {"0.1.0", "0.1.0-dev", 1},
	}
	for _, c := range cases {
		if got := compare(c.a, c.b); got != c.want {
			t.Errorf("compare(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestApplyRefusesUnsigned(t *testing.T) {
	PublicKey = ""
	u := New("x/y", "0.1.0")
	if err := u.Apply(t.Context(), &Release{}); err == nil {
		t.Fatal("unsigned build must refuse updates")
	}
}

func TestFetchReportsProgress(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 300_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body)
	}))
	defer srv.Close()
	u := &Updater{client: srv.Client()}
	var got []int
	b, err := u.fetch(t.Context(), srv.URL, 1<<20, func(p int) { got = append(got, p) })
	if err != nil || len(b) != len(body) {
		t.Fatal(err, len(b))
	}
	if len(got) < 2 || got[len(got)-1] != 100 || !slices.IsSorted(got) {
		t.Fatalf("progress %v", got)
	}
	if _, err := u.fetch(t.Context(), srv.URL, 1000, nil); err == nil {
		t.Fatal("oversized download accepted")
	}
}
