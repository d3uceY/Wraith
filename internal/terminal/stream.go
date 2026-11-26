package terminal

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
	"unicode/utf8"
)

// Stream is a bounded, append-only byte stream with absolute cursors.
//
// A reader passes the cursor it last consumed and receives the bytes written
// since then. When the writer outruns the configured buffer the oldest bytes
// are dropped; the reader is told how many bytes it missed and resumes at the
// oldest retained offset. Absolute offsets never rewind for the life of the
// stream.
type Stream struct {
	mu        sync.Mutex
	buf       []byte
	head      int
	size      int
	limit     int
	base      int64
	total     int64
	eof       bool
	lastWrite time.Time
	notify    chan struct{}
}

// ReadResult is one non-blocking or long-polling read.
type ReadResult struct {
	Data     []byte
	Next     int64
	Dropped  int64
	Total    int64
	EOF      bool
	Adjusted bool
	TimedOut bool
}

// NewStream creates a stream that retains at most limit bytes. Small limits are
// raised to 64 bytes so the ring arithmetic stays useful in tests.
func NewStream(limit int) *Stream {
	if limit < 64 {
		limit = 64
	}
	return &Stream{limit: limit, notify: make(chan struct{})}
}

// Write appends p to the stream. It always reports len(p) and never blocks on a
// reader; a slow reader loses the oldest bytes instead.
func (s *Stream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eof {
		return 0, io.ErrClosedPipe
	}
	if s.buf == nil {
		s.buf = make([]byte, s.limit)
	}
	n := len(p)
	s.total += int64(n)
	s.lastWrite = time.Now()

	if n >= s.limit {
		copy(s.buf, p[n-s.limit:])
		s.head = 0
		s.size = s.limit
		s.base = s.total - int64(s.limit)
		s.wakeLocked()
		return n, nil
	}

	if s.size+n > s.limit {
		drop := s.size + n - s.limit
		s.head = (s.head + drop) % s.limit
		s.size -= drop
		s.base += int64(drop)
	}
	tail := (s.head + s.size) % s.limit
	first := copy(s.buf[tail:], p)
	if first < n {
		copy(s.buf, p[first:])
	}
	s.size += n
	s.wakeLocked()
	return n, nil
}

// Close marks the stream at end-of-file and wakes every waiter. Bytes already
// written remain readable. Additional writes fail with io.ErrClosedPipe.
func (s *Stream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.eof {
		return
	}
	s.eof = true
	s.wakeLocked()
}

// Read returns bytes at or after from, waiting up to wait for new data or EOF.
// A wait of zero returns immediately.
func (s *Stream) Read(ctx context.Context, from int64, max int, wait time.Duration) (ReadResult, error) {
	if max <= 0 {
		max = 64 * 1024
	}
	if from < 0 {
		from = 0
	}
	deadline := time.Now().Add(wait)

	for {
		s.mu.Lock()
		adjusted := false
		if from > s.total {
			from = s.total
			adjusted = true
		}
		start := from
		var dropped int64
		if start < s.base {
			dropped = s.base - start
			start = s.base
		}
		available := s.total - start
		if available > 0 || s.eof || wait <= 0 {
			n := max
			if int64(n) > available {
				n = int(available)
			}
			chunk := s.sliceLocked(start-s.base, n)
			if len(chunk) < n {
				n = len(chunk)
			}
			if n < len(chunk) {
				chunk = chunk[:n]
			}
			next := start + int64(n)
			res := ReadResult{
				Data:     chunk,
				Next:     next,
				Dropped:  dropped,
				Total:    s.total,
				EOF:      s.eof,
				Adjusted: adjusted,
			}
			s.mu.Unlock()
			return res, nil
		}
		notify := s.notify
		total := s.total
		eof := s.eof
		s.mu.Unlock()

		if wait <= 0 {
			return ReadResult{Next: from, Dropped: dropped, Total: total, EOF: eof, Adjusted: adjusted}, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ReadResult{Next: from, Dropped: dropped, Total: total, EOF: eof, Adjusted: adjusted, TimedOut: true}, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ReadResult{}, ctx.Err()
		case <-notify:
			timer.Stop()
		case <-timer.C:
			return ReadResult{Next: from, Dropped: dropped, Total: total, EOF: eof, Adjusted: adjusted, TimedOut: true}, nil
		}
	}
}

func (s *Stream) sliceLocked(offset int64, n int) []byte {
	if n <= 0 {
		return nil
	}
	pos := (s.head + int(offset)) % s.limit
	out := make([]byte, n)
	first := copy(out, s.buf[pos:])
	if first < n {
		copy(out[first:], s.buf[:n-first])
	}
	// Do not hand a reader half a UTF-8 rune at the end of a chunk. The cursor
	// still advances over the whole rune on the next read.
	if int(offset)+n < s.size && !utf8.RuneStart(s.byteAtLocked(offset+int64(n))) {
		cut := n
		for cut > 0 {
			cut--
			if utf8.RuneStart(out[cut]) {
				break
			}
		}
		if cut > 0 {
			out = out[:cut]
		}
	}
	return out
}

func (s *Stream) byteAtLocked(offset int64) byte {
	return s.buf[(s.head+int(offset))%s.limit]
}

func (s *Stream) wakeLocked() {
	close(s.notify)
	s.notify = make(chan struct{})
}

// Tail returns up to max of the most recent bytes still retained. It is a
// copy and does not move any cursor.
func (s *Stream) Tail(max int) []byte {
	if max <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.size
	if max < n {
		n = max
	}
	if n == 0 {
		return nil
	}
	return s.sliceLocked(int64(s.size-n), n)
}

// LastWrite is when bytes were last appended, or the zero time before any.
func (s *Stream) LastWrite() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastWrite
}

// Total is the absolute offset one past the last byte ever written.
func (s *Stream) Total() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

// Base is the absolute offset of the oldest retained byte.
func (s *Stream) Base() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base
}

// Limit is the maximum number of retained bytes.
func (s *Stream) Limit() int { return s.limit }

// Closed reports whether the writer has been closed.
func (s *Stream) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eof
}

// ErrStreamClosed is returned when a caller tries to read a stream that has
// already been closed and fully drained? Streams are readable after close, so
// this exists only for API clarity in callers that need a sentinel.
var ErrStreamClosed = errors.New("stream closed")
