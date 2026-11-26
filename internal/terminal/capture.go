package terminal

import (
	"bytes"
	"fmt"
	"sync"
	"time"
)

// Capture keeps the beginning and the end of a byte stream up to limit bytes
// of content. The middle is dropped and replaced with one marker when a
// command produces more output than the caller asked for.
//
// A Capture is written by a copy goroutine while the exec loop inspects its
// tail, so every access takes the lock.
type Capture struct {
	mu        sync.Mutex
	limit     int
	headLimit int
	head      []byte
	tail      []byte
	total     int64
	lastWrite time.Time
}

// NewCapture creates a capture with a total content budget of limit bytes.
func NewCapture(limit int) *Capture {
	if limit < 64 {
		limit = 64
	}
	head := limit / 2
	return &Capture{limit: limit, headLimit: head}
}

func (c *Capture) Write(p []byte) (int, error) {
	n := len(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += int64(n)
	c.lastWrite = time.Now()
	if len(c.head) < c.headLimit {
		room := c.headLimit - len(c.head)
		take := room
		if take > len(p) {
			take = len(p)
		}
		c.head = append(c.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return n, nil
	}
	c.tail = append(c.tail, p...)
	tailLimit := c.limit - c.headLimit
	if len(c.tail) > tailLimit {
		c.tail = append([]byte(nil), c.tail[len(c.tail)-tailLimit:]...)
	}
	return n, nil
}

// Bytes returns the retained content, with a marker in place of dropped bytes.
func (c *Capture) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.total <= int64(c.limit) {
		out := make([]byte, 0, len(c.head)+len(c.tail))
		out = append(out, c.head...)
		out = append(out, c.tail...)
		return out
	}
	omitted := c.total - int64(len(c.head)) - int64(len(c.tail))
	var buf bytes.Buffer
	buf.Write(c.head)
	fmt.Fprintf(&buf, "\n… [wraith: %d bytes omitted] …\n", omitted)
	buf.Write(c.tail)
	return buf.Bytes()
}

// Tail returns at most max of the most recent bytes retained by the capture.
// It never includes the omission marker: callers use it to inspect the last
// line of live output, not to present output.
func (c *Capture) Tail(max int) []byte {
	if max <= 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.tail) >= max {
		return append([]byte(nil), c.tail[len(c.tail)-max:]...)
	}
	// Before the tail fills, the newest bytes are still in head.
	need := max - len(c.tail)
	head := c.head
	if len(head) > need {
		head = head[len(head)-need:]
	}
	out := make([]byte, 0, len(head)+len(c.tail))
	out = append(out, head...)
	out = append(out, c.tail...)
	return out
}

// LastWrite is when bytes were last appended, or the zero time before any.
func (c *Capture) LastWrite() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastWrite
}

// Truncated reports whether any bytes were dropped.
func (c *Capture) Truncated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total > int64(c.limit)
}

// Total is the number of bytes written, including dropped bytes.
func (c *Capture) Total() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total
}

// Limit is the content budget.
func (c *Capture) Limit() int { return c.limit }
