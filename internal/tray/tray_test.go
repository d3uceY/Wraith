package tray

import (
	"strings"
	"testing"
)

func TestTruncate(t *testing.T) {
	if got := truncate("short", 20); got != "short" {
		t.Fatalf("truncate short = %q", got)
	}
	if got := truncate("abcdefghij", 7); got != "abcd..." {
		t.Fatalf("truncate long = %q", got)
	}
	// Truncation must not split a multi-byte rune.
	got := truncate("héllo wörld", 8)
	if !strings.HasSuffix(got, "...") || len([]rune(got)) != 8 {
		t.Fatalf("truncate unicode = %q", got)
	}
	for _, r := range got {
		if r == '�' {
			t.Fatalf("truncate produced a broken rune: %q", got)
		}
	}
}

func TestTooltipText(t *testing.T) {
	got := tooltipText("1.2.3", "http://127.0.0.1:7799/mcp", 0, 0)
	want := "Wraith 1.2.3 — 0 sessions — 127.0.0.1:7799/mcp"
	if got != want {
		t.Fatalf("tooltip = %q, want %q", got, want)
	}
	if got := tooltipText("", "", 1, 0); got != "Wraith dev — 1 session — no endpoint" {
		t.Fatalf("fallback tooltip = %q", got)
	}
	if got := tooltipText("dev", "https://wraith.example:8443/mcp/", 3, 0); got != "Wraith dev — 3 sessions — wraith.example:8443/mcp" {
		t.Fatalf("https tooltip = %q", got)
	}
	if got := tooltipText("dev", "http://127.0.0.1:7799/mcp", 1, 1); got != "Wraith dev — 1 session · 1 job — 127.0.0.1:7799/mcp" {
		t.Fatalf("job tooltip = %q", got)
	}
	if got := tooltipText("dev", "http://127.0.0.1:7799/mcp", 0, 2); got != "Wraith dev — 0 sessions · 2 jobs — 127.0.0.1:7799/mcp" {
		t.Fatalf("jobs tooltip = %q", got)
	}
}

func TestTooltipTextNeverEmptyAndBounded(t *testing.T) {
	long := "http://127.0.0.1:7799/" + strings.Repeat("very-long-segment/", 20)
	got := tooltipText("", long, 12, 0)
	if got == "" {
		t.Fatal("tooltip must never be empty")
	}
	if len([]rune(got)) > maxTooltipRunes {
		t.Fatalf("tooltip has %d runes, want <= %d", len([]rune(got)), maxTooltipRunes)
	}
	if !strings.HasPrefix(got, "Wraith dev — 12 sessions — ") {
		t.Fatalf("tooltip prefix = %q", got)
	}
}
