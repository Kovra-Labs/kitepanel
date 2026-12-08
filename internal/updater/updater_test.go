package updater

import "testing"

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
