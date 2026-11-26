package terminal

import (
	"bytes"
	"fmt"
)

// Capture keeps the beginning and the end of a byte stream up to limit bytes
// of content. The middle is dropped and replaced with one marker when a
// command produces more output than the caller asked for.
type Capture struct {
	limit     int
	headLimit int
	head      []byte
	tail      []byte
	total     int64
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
	c.total += int64(n)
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

// Truncated reports whether any bytes were dropped.
func (c *Capture) Truncated() bool { return c.total > int64(c.limit) }

// Total is the number of bytes written, including dropped bytes.
func (c *Capture) Total() int64 { return c.total }

// Limit is the content budget.
func (c *Capture) Limit() int { return c.limit }
