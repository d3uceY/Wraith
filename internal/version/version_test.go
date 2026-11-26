package version

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGet(t *testing.T) {
	info := Get()
	if info.Name != "wraith" || info.Version == "" || info.Platform == "" {
		t.Fatalf("info = %+v", info)
	}
	if !strings.Contains(String(), info.Version) {
		t.Fatalf("String() = %q", String())
	}
	if _, err := json.Marshal(info); err != nil {
		t.Fatal(err)
	}
}
