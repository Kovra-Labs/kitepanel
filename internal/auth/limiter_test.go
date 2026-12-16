package auth

import (
	"testing"
	"time"
)

func TestLimiterGroupsIPv6(t *testing.T) {
	l := NewLimiter(2, time.Minute, time.Minute)
	l.Fail("2001:db8:1:2::1")
	l.Fail("2001:db8:1:2:ffff::9")
	for key, want := range map[string]bool{
		"2001:db8:1:2:abcd::5": false, // same /64
		"2001:db8:1:3::1":      true,
		"203.0.113.7":          true,
		"u:alice":              true,
	} {
		if ok, _ := l.Allowed(key); ok != want {
			t.Errorf("%s allowed: %v", key, ok)
		}
	}
	l.Fail("203.0.113.7")
	l.Fail("::ffff:203.0.113.7")
	if ok, _ := l.Allowed("203.0.113.7"); ok {
		t.Error("the mapped form of an IPv4 address counts separately")
	}
	if ok, _ := l.Allowed("203.0.113.8"); !ok {
		t.Error("IPv4 neighbours are locked")
	}
	l.Reset("2001:db8:1:2::7")
	if ok, _ := l.Allowed("2001:db8:1:2::1"); !ok {
		t.Error("still locked after a reset")
	}
}

func TestLimiterTake(t *testing.T) {
	l := NewLimiter(3, time.Minute, time.Minute)
	n := 0
	for range 10 {
		if l.Take("u:alice") {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d attempts went through, want 3", n)
	}
}
