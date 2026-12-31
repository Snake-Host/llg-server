package main

import "testing"

func TestNormalizeEndpoint(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{"docker IPv4", "172.20.0.3:41001", "172.20.0.3:41001", true},
		{"public IPv4", "203.0.113.5:51820", "203.0.113.5:51820", true},
		{"bracketed IPv6", "[fd00::2]:41001", "[fd00::2]:41001", true},
		{"IPv4-mapped IPv6", "[::ffff:172.20.0.3]:41001", "172.20.0.3:41001", true},
		{"empty", "", "", false},
		{"no port", "not-an-endpoint", "", false},
		{"missing port", "172.20.0.3", "", false},
		{"none marker", "(none)", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := normalizeEndpoint(tt.raw)
			if ok != tt.wantOK {
				t.Fatalf("normalizeEndpoint(%q) ok = %v, want %v", tt.raw, ok, tt.wantOK)
			}
			if got != tt.want {
				t.Errorf("normalizeEndpoint(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}
