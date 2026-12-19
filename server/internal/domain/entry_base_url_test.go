package domain

import "testing"

func TestEntryBaseURL(t *testing.T) {
	cases := []struct {
		name   string
		public string
		secure bool
		host   string
		want   string
	}{
		{"no public address, plain request", "", false, "192.0.2.10:7820", "http://192.0.2.10:7820"},
		{"no public address, secure request", "", true, "odea.example.org", "https://odea.example.org"},
		{"no public address, no host", "", false, "  ", "http://odea.example"},
		{"public address wins over a plain request", "https://odea.example.com", false, "192.0.2.10:7820", "https://odea.example.com"},
		{"public address wins over another secure host", "https://odea.example.com", true, "other.example.org", "https://odea.example.com"},
		{"trailing slash and case are normalized", " HTTPS://Odea.Example.com/ ", false, "x", "https://odea.example.com"},
		{"public address keeps its port", "https://odea.example.com:8443", false, "x", "https://odea.example.com:8443"},
		{"explicit http public address is kept", "http://odea.example.com", true, "x", "http://odea.example.com"},
		{"no scheme falls back to the request", "odea.example.com", true, "req.example.org", "https://req.example.org"},
		{"unsupported scheme falls back", "ftp://odea.example.com", false, "req.example.org", "http://req.example.org"},
		{"path falls back", "https://odea.example.com/app", false, "req.example.org", "http://req.example.org"},
		{"query falls back", "https://odea.example.com?x=1", false, "req.example.org", "http://req.example.org"},
		{"fragment falls back", "https://odea.example.com#a", false, "req.example.org", "http://req.example.org"},
		{"user info falls back", "https://user:pw@odea.example.com", false, "req.example.org", "http://req.example.org"},
		{"missing host falls back", "https://", false, "req.example.org", "http://req.example.org"},
		{"javascript scheme falls back", "javascript:alert(1)", false, "req.example.org", "http://req.example.org"},
		{"ipv6 literal with port is kept", "https://[::1]:8443", false, "x", "https://[::1]:8443"},
		{"ipv6 literal without port is kept", "https://[2001:db8::1]/", false, "x", "https://[2001:db8::1]"},
		{"inner space falls back", "https://odea .example.com", false, "req.example.org", "http://req.example.org"},
		{"empty port falls back", "https://odea.example.com:", false, "req.example.org", "http://req.example.org"},
		{"port zero falls back", "https://odea.example.com:0", false, "req.example.org", "http://req.example.org"},
		{"port out of range falls back", "https://odea.example.com:99999", false, "req.example.org", "http://req.example.org"},
		{"non numeric port falls back", "https://odea.example.com:http", false, "req.example.org", "http://req.example.org"},
		{"garbage falls back", "https://%zz", false, "req.example.org", "http://req.example.org"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EntryBaseURL(tc.public, tc.secure, tc.host); got != tc.want {
				t.Fatalf("EntryBaseURL(%q, %v, %q) = %q, want %q", tc.public, tc.secure, tc.host, got, tc.want)
			}
		})
	}
}
