package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestStreamCursorAndDrop(t *testing.T) {
	s := NewStream(64)
	if _, err := s.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	r, err := s.Read(context.Background(), 0, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != "hel" || r.Next != 3 || r.Total != 5 {
		t.Fatalf("first read = %q next=%d total=%d", r.Data, r.Next, r.Total)
	}
	r, err = s.Read(context.Background(), r.Next, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != "lo" || r.Next != 5 {
		t.Fatalf("second read = %q next=%d", r.Data, r.Next)
	}

	// Push past the 64-byte window. The oldest 11 bytes must be dropped.
	if _, err := s.Write([]byte(strings.Repeat("x", 70))); err != nil {
		t.Fatal(err)
	}
	r, err = s.Read(context.Background(), 0, 256, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Data) != 64 {
		t.Fatalf("retained %d bytes, want 64", len(r.Data))
	}
	if r.Dropped != 11 || r.Next != 75 || r.Total != 75 {
		t.Fatalf("dropped=%d next=%d total=%d", r.Dropped, r.Next, r.Total)
	}
}

func TestStreamWaitsForWrite(t *testing.T) {
	s := NewStream(64)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = s.Write([]byte("late"))
	}()
	r, err := s.Read(context.Background(), 0, 64, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != "late" || r.TimedOut {
		t.Fatalf("read = %+v", r)
	}
}

func TestStreamTimeout(t *testing.T) {
	s := NewStream(64)
	start := time.Now()
	r, err := s.Read(context.Background(), 0, 64, 30*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !r.TimedOut || r.Next != 0 || len(r.Data) != 0 {
		t.Fatalf("read = %+v", r)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("wait took %v", elapsed)
	}
}

func TestStreamUTF8Boundary(t *testing.T) {
	s := NewStream(64)
	_, _ = s.Write([]byte("héllo"))
	r, err := s.Read(context.Background(), 0, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != "h" {
		t.Fatalf("expected one complete rune, got %q", r.Data)
	}
	r, err = s.Read(context.Background(), r.Next, 64, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != "éllo" {
		t.Fatalf("rest = %q", r.Data)
	}
}

func TestStreamCloseWakesReader(t *testing.T) {
	s := NewStream(64)
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.Close()
	}()
	start := time.Now()
	r, err := s.Read(context.Background(), 0, 64, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !r.EOF || !r.TimedOut == false {
		// EOF with no data: TimedOut must be false because the wait ended on
		// the close notification, not the timer.
		if r.TimedOut {
			t.Fatalf("close reported a timeout: %+v", r)
		}
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("close did not wake the reader promptly")
	}
}

func TestStreamCursorAheadIsClamped(t *testing.T) {
	s := NewStream(64)
	_, _ = s.Write([]byte("abc"))
	r, err := s.Read(context.Background(), 99, 64, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Adjusted || r.Next != 3 || len(r.Data) != 0 {
		t.Fatalf("read = %+v", r)
	}
}

func TestCaptureHeadAndTail(t *testing.T) {
	c := NewCapture(64)
	_, _ = c.Write([]byte("abcdefghij" + strings.Repeat("m", 80) + "klmno"))
	out := string(c.Bytes())
	if !c.Truncated() || c.Total() != 95 {
		t.Fatalf("truncated=%v total=%d", c.Truncated(), c.Total())
	}
	if !strings.HasPrefix(out, "abcdefghij") || !strings.HasSuffix(out, "klmno") {
		t.Fatalf("capture lost head or tail: %q", out)
	}
	if !strings.Contains(out, "bytes omitted") {
		t.Fatalf("capture has no omission marker: %q", out)
	}
}

func TestCaptureSmall(t *testing.T) {
	c := NewCapture(64)
	_, _ = c.Write([]byte("short"))
	if c.Truncated() || string(c.Bytes()) != "short" {
		t.Fatalf("capture = %q", c.Bytes())
	}
}
