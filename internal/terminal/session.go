package terminal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

// Session is one live process: a shell or a directly started command. Its
// stdout and stderr are captured independently so an agent can tell a program's
// answer apart from its diagnostics.
type Session struct {
	ID      string
	Command string
	Dir     string
	Shell   string
	PID     int
	Started time.Time

	cmd    *exec.Cmd
	stdin  *os.File
	stdout *Stream
	stderr *Stream
	proc   process

	done chan struct{}

	mu       sync.Mutex
	exitCode int
	hasExit  bool
	waitErr  error
	exitedAt time.Time

	stdinMu     sync.Mutex
	stdinClosed atomic.Bool
	closeOnce   sync.Once
	copyWG      sync.WaitGroup

	closed       atomic.Bool
	lastActivity atomic.Int64
}

// SessionInfo is the snapshot returned by terminal_list and terminal_open.
type SessionInfo struct {
	ID           string     `json:"session_id"`
	Command      string     `json:"command"`
	Shell        string     `json:"shell,omitempty"`
	Dir          string     `json:"cwd"`
	PID          int        `json:"pid"`
	Started      time.Time  `json:"started_at"`
	Running      bool       `json:"running"`
	ExitCode     *int       `json:"exit_code"`
	StdinOpen    bool       `json:"stdin_open"`
	StdoutCursor int64      `json:"stdout_cursor"`
	StderrCursor int64      `json:"stderr_cursor"`
	StdoutBytes  int64      `json:"stdout_bytes"`
	StderrBytes  int64      `json:"stderr_bytes"`
	UptimeMS     int64      `json:"uptime_ms"`
	ExitedAt     *time.Time `json:"exited_at,omitempty"`
}

// SessionRead is the result of one terminal_read call.
type SessionRead struct {
	SessionID string     `json:"session_id"`
	Stdout    ReadResult `json:"-"`
	Stderr    ReadResult `json:"-"`
	Running   bool       `json:"running"`
	ExitCode  *int       `json:"exit_code"`
}

func newSession(id string, cmd *exec.Cmd, display, shellKind string, stdout, stderr *Stream) *Session {
	s := &Session{
		ID:      id,
		Command: display,
		Dir:     cmd.Dir,
		Shell:   shellKind,
		Started: time.Now(),
		cmd:     cmd,
		stdout:  stdout,
		stderr:  stderr,
		done:    make(chan struct{}),
	}
	if cmd.Process != nil {
		s.PID = cmd.Process.Pid
	}
	s.touch()
	return s
}

func (s *Session) touch() { s.lastActivity.Store(time.Now().UnixNano()) }

func (s *Session) idleFor() time.Duration {
	ns := s.lastActivity.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

// Running reports whether the process is still alive.
func (s *Session) Running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (s *Session) exitCodeValue() *int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasExit {
		return nil
	}
	code := s.exitCode
	return &code
}

func (s *Session) exited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasExit
}

// Info returns a consistent snapshot of the session.
func (s *Session) Info() SessionInfo {
	s.mu.Lock()
	exitedAt := s.exitedAt
	hasExit := s.hasExit
	code := s.exitCode
	s.mu.Unlock()
	stdinClosed := s.stdinClosed.Load()

	info := SessionInfo{
		ID:           s.ID,
		Command:      s.Command,
		Shell:        s.Shell,
		Dir:          s.Dir,
		PID:          s.PID,
		Started:      s.Started,
		Running:      s.Running(),
		StdinOpen:    !stdinClosed && s.Running(),
		StdoutCursor: s.stdout.Total(),
		StderrCursor: s.stderr.Total(),
		StdoutBytes:  s.stdout.Total(),
		StderrBytes:  s.stderr.Total(),
		UptimeMS:     time.Since(s.Started).Milliseconds(),
	}
	if hasExit {
		info.ExitCode = &code
		if !exitedAt.IsZero() {
			t := exitedAt
			info.ExitedAt = &t
		}
	}
	return info
}

// Read consumes stdout and/or stderr independently. The cursors are absolute
// byte offsets and are safe to persist between calls.
func (s *Session) Read(ctx context.Context, streams string, stdoutCursor, stderrCursor int64, wait time.Duration, max int) (SessionRead, error) {
	s.touch()
	readStdout := streams == "" || streams == "both" || streams == "stdout"
	readStderr := streams == "" || streams == "both" || streams == "stderr"

	var (
		outRes, errRes ReadResult
		outErr, errErr error
		wg             sync.WaitGroup
	)
	read := func(st *Stream, cursor int64, active bool, dst *ReadResult, dstErr *error) {
		defer wg.Done()
		if !active {
			*dst = ReadResult{Next: cursor, Total: st.Total(), EOF: st.Closed()}
			return
		}
		*dst, *dstErr = st.Read(ctx, cursor, max, wait)
	}

	wg.Add(2)
	go read(s.stdout, stdoutCursor, readStdout, &outRes, &outErr)
	go read(s.stderr, stderrCursor, readStderr, &errRes, &errErr)
	wg.Wait()
	if outErr != nil {
		return SessionRead{}, outErr
	}
	if errErr != nil {
		return SessionRead{}, errErr
	}
	return SessionRead{
		SessionID: s.ID,
		Stdout:    outRes,
		Stderr:    errRes,
		Running:   s.Running(),
		ExitCode:  s.exitCodeValue(),
	}, nil
}

// Write sends bytes to the process stdin. It refuses to block a tool call
// forever: when the timeout fires the stdin pipe is closed so the stuck write
// unwinds, and the caller is told the stream is no longer usable.
func (s *Session) Write(ctx context.Context, data []byte, closeAfter bool) (int, error) {
	s.stdinMu.Lock()
	defer s.stdinMu.Unlock()
	if s.stdinClosed.Load() {
		return 0, fmt.Errorf("stdin for session %s is already closed", s.ID)
	}
	if len(data) == 0 && !closeAfter {
		return 0, nil
	}

	type writeResult struct {
		n   int
		err error
	}
	if len(data) > 0 {
		ch := make(chan writeResult, 1)
		go func() {
			n, err := s.stdin.Write(data)
			ch <- writeResult{n: n, err: err}
		}()
		select {
		case res := <-ch:
			s.touch()
			if res.err != nil {
				return res.n, fmt.Errorf("writing stdin: %w", res.err)
			}
			if closeAfter {
				s.closeStdin()
			}
			return res.n, nil
		case <-ctx.Done():
			// Closing the pipe is the only portable way to unblock a writer
			// that is stuck on a full pipe. The session's stdin is no longer
			// trustworthy after this point.
			s.closeStdin()
			return 0, fmt.Errorf("stdin write timed out; stdin was closed: %w", ctx.Err())
		}
	}
	if closeAfter {
		s.closeStdin()
	}
	return 0, nil
}

// closeStdin closes the stdin pipe once. It is intentionally not guarded by
// stdinMu: closing the pipe is how a write blocked in another goroutine is
// unblocked, and os.File.Close is safe to race with Write.
func (s *Session) closeStdin() {
	if s.stdinClosed.Swap(true) {
		return
	}
	_ = s.stdin.Close()
}

// Close terminates the process, waits for it, and releases its resources.
func (s *Session) Close(force bool, grace time.Duration) {
	s.closeOnce.Do(func() {
		s.closeStdin()

		if s.Running() {
			if force {
				_ = s.proc.Kill()
			} else {
				_ = s.proc.Graceful()
			}
			if grace <= 0 {
				grace = 2 * time.Second
			}
			if !waitClosed(s.done, grace) {
				_ = s.proc.Kill()
				waitClosed(s.done, 2*time.Second)
			}
		}
		_ = s.proc.Close()

		s.closed.Store(true)
		s.stdout.Close()
		s.stderr.Close()
	})
}

func (s *Session) isClosed() bool { return s.closed.Load() }

func waitClosed(done <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

func (s *Session) wait() {
	err := s.cmd.Wait()

	// The process has exited. Give the copy goroutines a brief moment to drain
	// what the OS still has buffered, then close the streams so readers see a
	// stable EOF. A grandchild that inherited the pipe must not keep the
	// session open forever.
	copied := make(chan struct{})
	go func() {
		s.copyWG.Wait()
		close(copied)
	}()
	select {
	case <-copied:
	case <-time.After(250 * time.Millisecond):
	}
	s.stdout.Close()
	s.stderr.Close()

	code := -1
	if s.cmd.ProcessState != nil {
		code = s.cmd.ProcessState.ExitCode()
	}
	now := time.Now()
	s.mu.Lock()
	s.exitCode = code
	s.hasExit = true
	s.waitErr = err
	s.exitedAt = now
	s.mu.Unlock()

	s.closeStdin()

	_ = s.proc.Close()
	close(s.done)
}
