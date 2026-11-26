package plex

import "testing"

func TestPlexDirectAddr(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"192-168-1-42.727cbabc.plex.direct:32400", "192.168.1.42:32400"},
		{"10-0-0-5.ABCDEF01.PLEX.DIRECT:443", "10.0.0.5:443"},
		{"999-1-1-1.abc.plex.direct:32400", "999-1-1-1.abc.plex.direct:32400"}, // not an IP
		{"evil.com.abc.plex.direct:32400", "evil.com.abc.plex.direct:32400"},
		{"192-168-1-42.abc.plex.direct.evil.com:443", "192-168-1-42.abc.plex.direct.evil.com:443"},
		{"plex.tv:443", "plex.tv:443"},
		{"tnas:32400", "tnas:32400"},
		{"no-port", "no-port"},
	} {
		if got := plexDirectAddr(tc.in); got != tc.want {
			t.Errorf("plexDirectAddr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
