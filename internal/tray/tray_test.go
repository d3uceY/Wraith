package tray

import "testing"

func TestTruncate(t *testing.T) {
	if got := truncate("short", 20); got != "short" {
		t.Fatalf("truncate short = %q", got)
	}
	if got := truncate("abcdefghij", 7); got != "abcd..." {
		t.Fatalf("truncate long = %q", got)
	}
}
