package unlock

import "testing"

// A random address is one the refresh takes, and others are refused.
func TestAddresses(t *testing.T) {
	for i := 0; i < 1000; i++ {
		if ip := RandomIP(); !ValidIP(ip) {
			t.Fatalf("RandomIP() = %q", ip)
		}
	}
	for _, s := range []string{DefaultIP, " 1.2.3.4 "} {
		if !ValidIP(s) {
			t.Errorf("ValidIP(%q) = false", s)
		}
	}
	for _, s := range []string{"", "1.2.3", "256.1.1.1", "::1", "::ffff:1.2.3.4", "abc"} {
		if ValidIP(s) {
			t.Errorf("ValidIP(%q) = true", s)
		}
	}
}
