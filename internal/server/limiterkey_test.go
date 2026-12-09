package server

import "testing"

func TestLimiterIPKey(t *testing.T) {
	cases := map[string]string{
		"192.0.2.7":            "192.0.2.7",
		"::ffff:192.0.2.7":     "192.0.2.7",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1": "2001:db8:1:2::/64",
		"not-an-ip":            "not-an-ip",
	}
	for in, want := range cases {
		if got := limiterIPKey(in); got != want {
			t.Errorf("limiterIPKey(%q) = %q, want %q", in, got, want)
		}
	}
}
