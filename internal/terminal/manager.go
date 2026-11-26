package terminal

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/d3uceY/Wraith/internal/shell"
)

const (
	DefaultMaxSessions = 32
	DefaultBufferBytes = 1 << 20
	DefaultExecTimeout = 30 * time.Second
	DefaultIdleTTL     = time.Hour
	DefaultExitedTTL   = 10 * time.Minute
	DefaultMaxOutput   = 128 << 10
	MaxExecTimeout     = 10 * time.Minute
	MaxOutputBytes     = 1 << 20
	MaxJobTimeout      = 24 * time.Hour
)

// Config controls the session manager's resource limits.
type Config struct {
	Workdir     string
	MaxSessions int
	BufferBytes int
	ExecTimeout time.Duration
	IdleTimeout time.Duration
	ExitedTTL   time.Duration
}

// DefaultConfig returns the limits used by the CLI when no flags override them.
func DefaultConfig() Config {
	return Config{
		MaxSessions: DefaultMaxSessions,
		BufferBytes: DefaultBufferBytes,
		ExecTimeout: DefaultExecTimeout,
		IdleTimeout: DefaultIdleTTL,
		ExitedTTL:   DefaultExitedTTL,
	}
}

// Manager owns every live and recently exited session and background job.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	sessions map[string]*Session
	jobs     map[string]*Session
	closed   bool
}

// NewManager creates a manager. The workdir must exist and be a directory.
func NewManager(cfg Config) (*Manager, error) {
	def := DefaultConfig()
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = def.MaxSessions
	}
	if cfg.BufferBytes <= 0 {
		cfg.BufferBytes = def.BufferBytes
	}
	if cfg.BufferBytes < 64 {
		cfg.BufferBytes = 64
	}
	if cfg.ExecTimeout <= 0 {
		cfg.ExecTimeout = def.ExecTimeout
	}
	if cfg.ExecTimeout > MaxExecTimeout {
		cfg.ExecTimeout = MaxExecTimeout
	}
	if cfg.IdleTimeout < 0 {
		cfg.IdleTimeout = 0
	}
	if cfg.ExitedTTL < 0 {
		cfg.ExitedTTL = 0
	}
	if cfg.Workdir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		cfg.Workdir = wd
	}
	wd, err := expandDir(cfg.Workdir, "")
	if err != nil {
		return nil, fmt.Errorf("workdir: %w", err)
	}
	cfg.Workdir = wd
	return &Manager{
		cfg:      cfg,
		sessions: make(map[string]*Session),
		jobs:     make(map[string]*Session),
	}, nil
}

// Config returns a copy of the manager configuration.
func (m *Manager) Config() Config { return m.cfg }

// Workdir is the default directory for commands that do not name one.
func (m *Manager) Workdir() string { return m.cfg.Workdir }

// OpenOptions describes a persistent session.
type OpenOptions struct {
	// Command, when set, is started directly. When empty, a shell session is
	// started using Shell.
	Command string
	Args    []string
	Shell   string
	Cwd     string
	Env     []string
}

// ExecOptions describes one command whose output is captured and returned.
type ExecOptions struct {
	Command   string
	Script    string
	Args      []string
	Shell     string
	Cwd       string
	Env       []string
	Stdin     []byte
	Timeout   time.Duration
	MaxOutput int
	// OutputFile and StderrFile receive the complete stream. The in-memory
	// capture still gives totals and a preview; the files are never truncated
	// by MaxOutput.
	OutputFile string
	StderrFile string
	// InputIdle enables prompt detection: when the newest output is a
	// prompt-looking line and nothing arrives for this long, the process tree
	// is stopped and WaitingForInput is set. Zero disables it.
	InputIdle time.Duration
}

// ExecResult is the captured result of a one-shot command.
type ExecResult struct {
	Command         string
	Shell           string
	Cwd             string
	Stdout          []byte
	Stderr          []byte
	ExitCode        *int
	TimedOut        bool
	Canceled        bool
	WaitingForInput bool
	Prompt          string
	Duration        time.Duration
	StdoutTotal     int64
	StderrTotal     int64
	StdoutTruncated bool
	StderrTruncated bool
	StdoutFile      string
	StderrFile      string
	StdoutFileBytes int64
	StderrFileBytes int64
	StdoutFileErr   string
	StderrFileErr   string
}

// JobOptions describes a command started in the background.
type JobOptions struct {
	Command    string
	Script     string
	Args       []string
	Shell      string
	Cwd        string
	Env        []string
	Stdin      []byte
	CloseStdin bool
	Timeout    time.Duration
}

// Open starts a persistent shell or direct process.
func (m *Manager) Open(ctx context.Context, opts OpenOptions) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Command) == "" && len(opts.Args) > 0 {
		return nil, errors.New("args require a command; leave args empty to open a shell")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("wraith is shutting down")
	}
	if m.countLocked() >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, m.limitError()
	}
	m.mu.Unlock()

	cmd, display, shellKind, _, err := m.buildCommand(commandSpec{
		Command: opts.Command,
		Args:    opts.Args,
		Shell:   opts.Shell,
		Cwd:     opts.Cwd,
		Env:     opts.Env,
		Direct:  opts.Command != "",
	})
	if err != nil {
		return nil, err
	}

	ses, err := m.startSession(cmd, display, shellKind, KindSession)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		ses.Close(true, 0)
		return nil, errors.New("wraith is shutting down")
	}
	if m.countLocked() >= m.cfg.MaxSessions {
		m.mu.Unlock()
		ses.Close(true, 0)
		return nil, m.limitError()
	}
	m.sessions[ses.ID] = ses
	m.mu.Unlock()
	return ses, nil
}

// countLocked counts sessions and jobs together; both cost a process.
func (m *Manager) countLocked() int { return len(m.sessions) + len(m.jobs) }

func (m *Manager) limitError() error {
	return fmt.Errorf("session limit reached (%d); close a session or job with terminal_close and retry", m.cfg.MaxSessions)
}

// Exec runs command, waits for it, and returns both streams plus the exit code.
// A command that fails to start is an error; a command that starts and exits
// non-zero is a successful call with a non-zero ExitCode.
func (m *Manager) Exec(ctx context.Context, opts ExecOptions) (ExecResult, error) {
	if err := ctx.Err(); err != nil {
		return ExecResult{}, err
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return ExecResult{}, errors.New("wraith is shutting down")
	}
	if strings.TrimSpace(opts.Command) == "" && strings.TrimSpace(opts.Script) == "" {
		return ExecResult{}, errors.New("command or script is required")
	}
	if len(opts.Args) > 0 && strings.TrimSpace(opts.Shell) != "none" {
		return ExecResult{}, errors.New("args can only be used with shell=none; put the arguments in the command string")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = m.cfg.ExecTimeout
	}
	if timeout > MaxExecTimeout {
		timeout = MaxExecTimeout
	}
	maxOutput := opts.MaxOutput
	if maxOutput <= 0 {
		maxOutput = DefaultMaxOutput
	}
	if maxOutput > MaxOutputBytes {
		maxOutput = MaxOutputBytes
	}

	cmd, display, shellKind, cleanup, err := m.buildCommand(commandSpec{
		Command: opts.Command,
		Script:  opts.Script,
		Args:    opts.Args,
		Shell:   opts.Shell,
		Cwd:     opts.Cwd,
		Env:     opts.Env,
	})
	if err != nil {
		return ExecResult{}, err
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Resolve the sinks before starting anything so an unusable path fails
	// without running the command. The files themselves are opened after the
	// process starts so a command that cannot start never truncates one.
	stdoutPath, err := resolveFileTarget("output_file", opts.OutputFile, cmd.Dir)
	if err != nil {
		return ExecResult{}, err
	}
	stderrPath, err := resolveFileTarget("stderr_file", opts.StderrFile, cmd.Dir)
	if err != nil {
		return ExecResult{}, err
	}
	if stdoutPath != "" && stderrPath != "" && samePath(stdoutPath, stderrPath) {
		return ExecResult{}, errors.New("output_file and stderr_file must be different paths")
	}

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return ExecResult{}, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return ExecResult{}, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return ExecResult{}, err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	configureProcess(cmd)

	started := time.Now()
	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW, stderrR, stderrW)
		return ExecResult{}, fmt.Errorf("starting %q: %w", display, err)
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	proc, attachErr := attachProcess(cmd)
	if proc == nil {
		proc = noProcess{}
	}
	if attachErr != nil {
		// The process still starts; it may just not be killable as a tree.
		_ = attachErr
	}

	stdoutFile, err := createOutputFile(stdoutPath)
	if err != nil {
		_ = proc.Kill()
		_ = cmd.Wait()
		closeAll(stdoutR, stderrR, stdinW)
		_ = proc.Close()
		return ExecResult{}, fmt.Errorf("output_file: %w", err)
	}
	if stdoutFile != nil {
		defer stdoutFile.Close()
	}
	stderrFile, err := createOutputFile(stderrPath)
	if err != nil {
		_ = proc.Kill()
		_ = cmd.Wait()
		_ = stdoutFile.Close()
		closeAll(stdoutR, stderrR, stdinW)
		_ = proc.Close()
		return ExecResult{}, fmt.Errorf("stderr_file: %w", err)
	}
	if stderrFile != nil {
		defer stderrFile.Close()
	}

	stdout := NewCapture(maxOutput)
	stderr := NewCapture(maxOutput)
	outSink := &execSink{capture: stdout, file: stdoutFile}
	errSink := &execSink{capture: stderr, file: stderrFile}
	var copyWG sync.WaitGroup
	copyWG.Add(2)
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(outSink, stdoutR)
		_ = stdoutR.Close()
	}()
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(errSink, stderrR)
		_ = stderrR.Close()
	}()

	stdinDone := make(chan struct{})
	go func() {
		defer close(stdinDone)
		if len(opts.Stdin) > 0 {
			_, _ = stdinW.Write(opts.Stdin)
		}
		_ = stdinW.Close()
	}()

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	var (
		waitErr         error
		timedOut        bool
		canceled        bool
		waitingForInput bool
		prompt          string
	)
	var promptTicker *time.Ticker
	if opts.InputIdle > 0 {
		promptTicker = time.NewTicker(200 * time.Millisecond)
		defer promptTicker.Stop()
	}
	var promptTick <-chan time.Time
	if promptTicker != nil {
		promptTick = promptTicker.C
	}
	lastTotal := int64(-1)
	lastActivity := time.Now()
waitLoop:
	for {
		select {
		case waitErr = <-waitCh:
			break waitLoop
		case <-execCtx.Done():
			if ctx.Err() != nil {
				canceled = true
			} else {
				timedOut = true
			}
			_ = proc.Kill()
			waitErr = <-waitCh
			_ = stdinW.Close()
			break waitLoop
		case <-promptTick:
			total := stdout.Total() + stderr.Total()
			if total != lastTotal {
				lastTotal = total
				lastActivity = time.Now()
				continue
			}
			if time.Since(lastActivity) < opts.InputIdle {
				continue
			}
			if p, ok := promptFrom(stdout, stderr); ok {
				waitingForInput = true
				prompt = p
				_ = proc.Kill()
				waitErr = <-waitCh
				_ = stdinW.Close()
				break waitLoop
			}
		}
	}

	// A grandchild can hold the pipes open after the direct child exits. Give
	// the copiers a moment, then close the read ends so Exec always returns.
	copied := make(chan struct{})
	go func() { copyWG.Wait(); close(copied) }()
	select {
	case <-copied:
	case <-time.After(2 * time.Second):
		_ = stdoutR.Close()
		_ = stderrR.Close()
		<-copied
	}
	select {
	case <-stdinDone:
	case <-time.After(250 * time.Millisecond):
		_ = stdinW.Close()
	}
	_ = proc.Close()
	_ = waitErr

	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	res := ExecResult{
		Command:         display,
		Shell:           shellKind,
		Cwd:             cmd.Dir,
		Stdout:          stdout.Bytes(),
		Stderr:          stderr.Bytes(),
		ExitCode:        &code,
		TimedOut:        timedOut,
		Canceled:        canceled,
		WaitingForInput: waitingForInput,
		Prompt:          prompt,
		Duration:        time.Since(started),
		StdoutTotal:     stdout.Total(),
		StderrTotal:     stderr.Total(),
		StdoutTruncated: stdout.Truncated(),
		StderrTruncated: stderr.Truncated(),
		StdoutFile:      stdoutPath,
		StderrFile:      stderrPath,
		StdoutFileBytes: outSink.written,
		StderrFileBytes: errSink.written,
	}
	if outSink.err != nil {
		res.StdoutFileErr = outSink.err.Error()
	}
	if errSink.err != nil {
		res.StderrFileErr = errSink.err.Error()
	}
	return res, nil
}

// execSink writes one stream to the in-memory capture and, when configured,
// to a file. File errors are recorded instead of aborting the copy: stopping
// the read would block a child on a full pipe until the timeout.
type execSink struct {
	capture io.Writer
	file    *os.File
	written int64
	err     error
}

func (s *execSink) Write(p []byte) (int, error) {
	n, _ := s.capture.Write(p)
	if s.file != nil && s.err == nil {
		written, err := s.file.Write(p)
		s.written += int64(written)
		if err != nil {
			s.err = err
		}
	}
	return n, nil
}

// Get returns a session or a job by id. Jobs are sessions with a different
// lifetime, so read, write and close accept either id.
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		return s, nil
	}
	if s, ok := m.jobs[id]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("unknown session %q", id)
}

// GetJob returns a background job by id.
func (m *Manager) GetJob(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.jobs[id]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("unknown job %q", id)
}

// StartJob starts a command in the background and returns its session. The job
// keeps running after the call returns; read it with Read, inspect its tail
// with Tail, and stop it with Close. Jobs are not closed for being idle, only
// for being finished.
func (m *Manager) StartJob(ctx context.Context, opts JobOptions) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Command) == "" && strings.TrimSpace(opts.Script) == "" {
		return nil, errors.New("command or script is required")
	}
	if len(opts.Args) > 0 && strings.TrimSpace(opts.Script) != "" {
		return nil, errors.New("args cannot be used with script")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("wraith is shutting down")
	}
	if m.countLocked() >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, m.limitError()
	}
	m.mu.Unlock()

	cmd, display, shellKind, cleanup, err := m.buildCommand(commandSpec{
		Command: opts.Command,
		Script:  opts.Script,
		Args:    opts.Args,
		Shell:   opts.Shell,
		Cwd:     opts.Cwd,
		Env:     opts.Env,
	})
	if err != nil {
		return nil, err
	}
	ses, err := m.startSession(cmd, display, shellKind, KindJob)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		ses.Close(true, 0)
		if cleanup != nil {
			cleanup()
		}
		return nil, errors.New("wraith is shutting down")
	}
	if m.countLocked() >= m.cfg.MaxSessions {
		m.mu.Unlock()
		ses.Close(true, 0)
		if cleanup != nil {
			cleanup()
		}
		return nil, m.limitError()
	}
	m.jobs[ses.ID] = ses
	m.mu.Unlock()

	// A script file must survive until the interpreter is done with it.
	if cleanup != nil {
		go func() {
			<-ses.done
			cleanup()
		}()
	}

	if len(opts.Stdin) > 0 || opts.CloseStdin {
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := func() error {
			defer cancel()
			_, err := ses.Write(writeCtx, opts.Stdin, opts.CloseStdin)
			return err
		}()
		if err != nil {
			m.removeJob(ses.ID)
			ses.Close(true, 0)
			return nil, err
		}
	}

	if opts.Timeout > 0 {
		timeout := opts.Timeout
		if timeout > MaxJobTimeout {
			timeout = MaxJobTimeout
		}
		go func() {
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case <-timer.C:
				ses.Close(true, 2*time.Second)
			case <-ses.done:
			}
		}()
	}
	return ses, nil
}

func (m *Manager) removeJob(id string) {
	m.mu.Lock()
	delete(m.jobs, id)
	m.mu.Unlock()
}

// CancelJob stops a job's process tree but keeps it readable so its final
// output and exit code can be collected. terminal_close removes it.
func (m *Manager) CancelJob(id string, force bool, grace time.Duration) (SessionInfo, error) {
	ses, err := m.GetJob(id)
	if err != nil {
		return SessionInfo{}, err
	}
	ses.Close(force, grace)
	return ses.Info(), nil
}

// List returns a stable snapshot of every session and job, oldest first.
func (m *Manager) List() []SessionInfo {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions)+len(m.jobs))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	for _, s := range m.jobs {
		all = append(all, s)
	}
	m.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].Started.Before(all[j].Started) })
	out := make([]SessionInfo, 0, len(all))
	for _, s := range all {
		out = append(out, s.Info())
	}
	return out
}

// ListJobs returns a stable snapshot of background jobs, oldest first.
func (m *Manager) ListJobs() []SessionInfo {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.jobs))
	for _, s := range m.jobs {
		all = append(all, s)
	}
	m.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].Started.Before(all[j].Started) })
	out := make([]SessionInfo, 0, len(all))
	for _, s := range all {
		out = append(out, s.Info())
	}
	return out
}

// Count returns the number of tracked sessions plus jobs.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.countLocked()
}

// SessionCount returns the number of persistent terminal sessions, excluding
// background jobs.
func (m *Manager) SessionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// JobCount returns the number of tracked background jobs.
func (m *Manager) JobCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.jobs)
}

// Close terminates a session or job, removes it, and returns its final
// snapshot.
func (m *Manager) Close(id string, force bool, grace time.Duration) (SessionInfo, error) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	} else {
		s, ok = m.jobs[id]
		if ok {
			delete(m.jobs, id)
		}
	}
	m.mu.Unlock()
	if !ok {
		return SessionInfo{}, fmt.Errorf("unknown session %q", id)
	}
	s.Close(force, grace)
	return s.Info(), nil
}

// CloseAll terminates every session and job. It is used during shutdown.
func (m *Manager) CloseAll(force bool) {
	m.mu.Lock()
	m.closed = true
	all := make([]*Session, 0, len(m.sessions)+len(m.jobs))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	for _, s := range m.jobs {
		all = append(all, s)
	}
	m.sessions = make(map[string]*Session)
	m.jobs = make(map[string]*Session)
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func(s *Session) {
			defer wg.Done()
			s.Close(force, 2*time.Second)
		}(s)
	}
	wg.Wait()
}

// RunSweeper closes sessions that have been idle too long, and forgets exited
// sessions after a grace period so their final output can still be read.
func (m *Manager) RunSweeper(ctx context.Context) {
	interval := 30 * time.Second
	if m.cfg.IdleTimeout > 0 && m.cfg.IdleTimeout < interval {
		interval = m.cfg.IdleTimeout / 2
	}
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.sweep()
		}
	}
}

func (m *Manager) sweep() {
	now := time.Now()
	type victim struct {
		s    *Session
		info SessionInfo
	}
	var victims []victim
	m.mu.Lock()
	for id, s := range m.sessions {
		info := s.Info()
		expire := false
		if info.Running && m.cfg.IdleTimeout > 0 && s.idleFor() > m.cfg.IdleTimeout {
			expire = true
		}
		if !info.Running && m.cfg.ExitedTTL > 0 && info.ExitedAt != nil && now.Sub(*info.ExitedAt) > m.cfg.ExitedTTL {
			expire = true
		}
		if expire {
			delete(m.sessions, id)
			victims = append(victims, victim{s: s, info: info})
		}
	}
	// A running job is never idle: it was started precisely to be left alone.
	// Finished jobs get the same read-again grace period as sessions.
	for id, s := range m.jobs {
		info := s.Info()
		if !info.Running && m.cfg.ExitedTTL > 0 && info.ExitedAt != nil && now.Sub(*info.ExitedAt) > m.cfg.ExitedTTL {
			delete(m.jobs, id)
			victims = append(victims, victim{s: s, info: info})
		}
	}
	m.mu.Unlock()
	for _, v := range victims {
		v.s.Close(v.info.Running, 2*time.Second)
	}
}

type commandSpec struct {
	Command string
	Script  string
	Args    []string
	Shell   string
	Cwd     string
	Env     []string
	Direct  bool
}

func (m *Manager) buildCommand(spec commandSpec) (*exec.Cmd, string, string, func(), error) {
	cwd, err := expandDir(spec.Cwd, m.cfg.Workdir)
	if err != nil {
		return nil, "", "", nil, err
	}
	env, err := mergeEnv(os.Environ(), spec.Env)
	if err != nil {
		return nil, "", "", nil, err
	}

	shellName := spec.Shell
	if strings.TrimSpace(shellName) == "" {
		shellName = "auto"
	}
	shellKind := "none"

	var cmd *exec.Cmd
	var display string
	var cleanup func()

	switch {
	case strings.TrimSpace(spec.Script) != "":
		if strings.TrimSpace(spec.Command) != "" {
			return nil, "", "", nil, errors.New("script and command cannot both be set")
		}
		if len(spec.Args) > 0 {
			return nil, "", "", nil, errors.New("args cannot be used with script")
		}
		sh, err := shell.Resolve(shellName)
		if err != nil {
			return nil, "", "", nil, err
		}
		if sh.Kind == shell.KindNone {
			return nil, "", "", nil, errors.New("script requires a shell; shell=none cannot run a script")
		}
		cmd, display, cleanup, err = scriptCommand(sh, spec.Script)
		if err != nil {
			return nil, "", "", nil, err
		}
		shellKind = string(sh.Kind)

	case spec.Direct:
		if strings.TrimSpace(spec.Command) == "" {
			return nil, "", "", nil, errors.New("command is required")
		}
		cmd = exec.Command(spec.Command, spec.Args...)
		display = formatArgv(spec.Command, spec.Args)

	default:
		sh, err := shell.Resolve(shellName)
		if err != nil {
			return nil, "", "", nil, err
		}
		shellKind = string(sh.Kind)
		switch {
		case sh.Kind == shell.KindNone:
			if strings.TrimSpace(spec.Command) == "" {
				return nil, "", "", nil, errors.New("command is required when shell is none")
			}
			cmd = exec.Command(spec.Command, spec.Args...)
			display = formatArgv(spec.Command, spec.Args)
		case spec.Command == "":
			path, args := sh.SessionArgv()
			cmd = exec.Command(path, args...)
			display = string(sh.Kind) + " shell"
		default:
			if len(spec.Args) > 0 {
				return nil, "", "", nil, errors.New("args can only be used with shell=none; put the arguments in the command string")
			}
			path, args := sh.ExecArgv(spec.Command)
			cmd = exec.Command(path, args...)
			display = spec.Command
		}
	}

	cmd.Dir = cwd
	cmd.Env = env
	return cmd, display, shellKind, cleanup, nil
}

// scriptCommand writes body to a temporary script file and returns a command
// that runs it verbatim. The returned cleanup must not run before the process
// has exited; job_start and Exec arrange that.
func scriptCommand(sh shell.Info, body string) (*exec.Cmd, string, func(), error) {
	dir, err := os.MkdirTemp("", "wraith-script-")
	if err != nil {
		return nil, "", nil, fmt.Errorf("creating a script directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	content := []byte(body)
	if sh.Kind == shell.KindCmd {
		// cmd.exe batch files are safest with CRLF line endings.
		content = []byte(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	} else {
		// A Windows-authored body sent to a POSIX shell must not carry CR into
		// every line; PowerShell accepts LF too.
		content = []byte(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"))
	}
	if sh.Kind == shell.KindPowerShell && !bytes.HasPrefix(content, []byte{0xEF, 0xBB, 0xBF}) {
		// Windows PowerShell 5.1 reads a .ps1 without a BOM as ANSI.
		content = append([]byte{0xEF, 0xBB, 0xBF}, content...)
	}

	file := filepath.Join(dir, "script"+sh.ScriptExt())
	if err := os.WriteFile(file, content, 0o600); err != nil {
		cleanup()
		return nil, "", nil, fmt.Errorf("writing the script file: %w", err)
	}
	path, args := sh.ScriptArgv(file)
	trimmed := strings.TrimRight(body, "\r\n")
	lines := strings.Count(trimmed, "\n") + 1
	if trimmed == "" {
		lines = 0
	}
	lineWord := "lines"
	if lines == 1 {
		lineWord = "line"
	}
	display := fmt.Sprintf("%s script (%d %s, %d bytes)", sh.Kind, lines, lineWord, len(body))
	return exec.Command(path, args...), display, cleanup, nil
}

func (m *Manager) startSession(cmd *exec.Cmd, display, shellKind, kind string) (*Session, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return nil, err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	configureProcess(cmd)

	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW, stderrR, stderrW)
		return nil, fmt.Errorf("starting %q: %w", display, err)
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	proc, _ := attachProcess(cmd)
	if proc == nil {
		proc = noProcess{}
	}

	stdout := NewStream(m.cfg.BufferBytes)
	stderr := NewStream(m.cfg.BufferBytes)
	s := newSession(newID(), cmd, display, shellKind, kind, stdout, stderr)
	s.stdin = stdinW
	s.proc = proc

	s.copyWG.Add(2)
	go func() {
		defer s.copyWG.Done()
		_, _ = io.Copy(stdout, stdoutR)
		_ = stdoutR.Close()
		stdout.Close()
	}()
	go func() {
		defer s.copyWG.Done()
		_, _ = io.Copy(stderr, stderrR)
		_ = stderrR.Close()
		stderr.Close()
	}()
	go s.wait()
	return s, nil
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("s%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func expandDir(cwd, base string) (string, error) {
	if cwd == "" {
		cwd = base
	}
	if cwd == "" {
		return "", errors.New("no working directory")
	}
	dir, err := resolvePath(cwd, base)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}

// resolvePath expands ~ and resolves a relative path against base (or the
// process working directory when base is empty). Unlike expandDir it does not
// require the target to exist.
func resolvePath(p, base string) (string, error) {
	if p == "" {
		return "", errors.New("path is required")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if len(p) == 1 {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		if base == "" {
			abs, err := filepath.Abs(p)
			if err != nil {
				return "", err
			}
			p = abs
		} else {
			p = filepath.Join(base, p)
		}
	}
	return filepath.Clean(p), nil
}

// ResolvePath expands ~ and resolves a relative path against base. It is the
// same resolution the terminal tools use, exposed for the file tools.
func ResolvePath(p, base string) (string, error) { return resolvePath(p, base) }

// resolveFileTarget validates a caller-supplied output path and creates its
// parent directory. It returns "" when the path is empty.
func resolveFileTarget(name, path, base string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	p, err := resolvePath(path, base)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return "", fmt.Errorf("%s: %s is a directory", name, p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

func createOutputFile(path string) (*os.File, error) {
	if path == "" {
		return nil, nil
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func mergeEnv(base []string, extra []string) ([]string, error) {
	if len(extra) == 0 {
		return base, nil
	}
	key := func(k string) string {
		if os.PathSeparator == '\\' {
			return strings.ToLower(k)
		}
		return k
	}
	order := make([]string, 0, len(base)+len(extra))
	values := make(map[string]string, len(base)+len(extra))
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		ck := key(k)
		if _, exists := values[ck]; !exists {
			order = append(order, k)
		}
		values[ck] = v
	}
	for _, kv := range extra {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("invalid env entry %q; use KEY=VALUE", kv)
		}
		if strings.ContainsRune(k, 0) || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("env entry %q contains a NUL byte", k)
		}
		ck := key(k)
		if _, exists := values[ck]; !exists {
			order = append(order, k)
		}
		values[ck] = v
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+values[key(k)])
	}
	return out, nil
}

func formatArgv(name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteArg(name))
	for _, a := range args {
		parts = append(parts, quoteArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteArg(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " \t\r\n\"'") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

type noProcess struct{}

func (noProcess) Graceful() error  { return nil }
func (noProcess) Interrupt() error { return nil }
func (noProcess) Terminate() error { return nil }
func (noProcess) Kill() error      { return nil }
func (noProcess) Close() error     { return nil }
