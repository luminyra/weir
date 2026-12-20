package admin

import (
	"fmt"
	"testing"
	"time"
)

func TestConsoleAllow(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	c := &console{}
	// An attacker failing to log in as every admin from one address
	// exhausts only that address.
	for i := range loginsPerSource {
		if !c.allow("203.0.113.7:4000", fmt.Sprintf("admin%d", i/loginsPerName), now) {
			t.Fatalf("attempt %d refused", i)
		}
	}
	if c.allow("203.0.113.7:4001", "someone", now) {
		t.Fatal("an address over its limit was allowed")
	}
	for i := range 100 {
		if !c.allow(fmt.Sprintf("198.51.100.%d:443", i), "admin0", now) {
			t.Fatalf("a legitimate admin from another address was locked out after %d", i)
		}
	}
	// One address may not try one name more than loginsPerName times.
	for range loginsPerName {
		c.allow("192.0.2.1:1", "alice", now)
	}
	if c.allow("192.0.2.1:2", "alice", now) || !c.allow("192.0.2.1:3", "bob", now) {
		t.Fatal("per-name limit wrong")
	}
	// An IPv6 host counts by its /64.
	for i := range loginsPerSource {
		c.allow(fmt.Sprintf("[2001:db8::%x]:1", i), fmt.Sprint(i), now)
	}
	if c.allow("[2001:db8::ffff]:1", "x", now) || !c.allow("[2001:db8:0:1::1]:1", "x", now) {
		t.Fatal("IPv6 /64 grouping wrong")
	}
	// Without an address, a name counts across clients.
	for range loginsPerName {
		c.allow("", "me:1", now)
	}
	if c.allow("", "me:1", now) || !c.allow("", "me:2", now) {
		t.Fatal("per-member limit wrong")
	}
	// The counts start again each minute.
	if !c.allow("203.0.113.7:4001", "someone", now.Add(61*time.Second)) {
		t.Fatal("limit not reset after a minute")
	}
}
