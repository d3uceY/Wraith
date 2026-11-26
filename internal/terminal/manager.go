package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

// Manager owns every live and recently exited session.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	sessions map[string]*Session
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
	return &Manager{cfg: cfg, sessions: make(map[string]*Session)}, nil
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
	Args      []string
	Shell     string
	Cwd       string
	Env       []string
	Stdin     []byte
	Timeout   time.Duration
	MaxOutput int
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
	Duration        time.Duration
	StdoutTotal     int64
	StderrTotal     int64
	StdoutTruncated bool
	StderrTruncated bool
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
	if len(m.sessions) >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, fmt.Errorf("session limit reached (%d); close a session with terminal_close and retry", m.cfg.MaxSessions)
	}
	m.mu.Unlock()

	cmd, display, shellKind, err := m.buildCommand(commandSpec{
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

	ses, err := m.startSession(cmd, display, shellKind)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		ses.Close(true, 0)
		return nil, errors.New("wraith is shutting down")
	}
	if len(m.sessions) >= m.cfg.MaxSessions {
		m.mu.Unlock()
		ses.Close(true, 0)
		return nil, fmt.Errorf("session limit reached (%d); close a session with terminal_close and retry", m.cfg.MaxSessions)
	}
	m.sessions[ses.ID] = ses
	m.mu.Unlock()
	return ses, nil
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
	if strings.TrimSpace(opts.Command) == "" {
		return ExecResult{}, errors.New("command is required")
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

	cmd, display, shellKind, err := m.buildCommand(commandSpec{
		Command: opts.Command,
		Args:    opts.Args,
		Shell:   opts.Shell,
		Cwd:     opts.Cwd,
		Env:     opts.Env,
	})
	if err != nil {
		return ExecResult{}, err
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

	stdout := NewCapture(maxOutput)
	stderr := NewCapture(maxOutput)
	var copyWG sync.WaitGroup
	copyWG.Add(2)
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(stdout, stdoutR)
		_ = stdoutR.Close()
	}()
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(stderr, stderrR)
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

	var waitErr error
	timedOut := false
	canceled := false
	select {
	case waitErr = <-waitCh:
	case <-execCtx.Done():
		if ctx.Err() != nil {
			canceled = true
		} else {
			timedOut = true
		}
		_ = proc.Kill()
		waitErr = <-waitCh
		_ = stdinW.Close()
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
		Duration:        time.Since(started),
		StdoutTotal:     stdout.Total(),
		StderrTotal:     stderr.Total(),
		StdoutTruncated: stdout.Truncated(),
		StderrTruncated: stderr.Truncated(),
	}
	return res, nil
}

// Get returns a session by id.
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("unknown session %q", id)
	}
	return s, nil
}

// List returns a stable snapshot of every session, oldest first.
func (m *Manager) List() []SessionInfo {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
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

// Count returns the number of tracked sessions.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// Close terminates a session, removes it, and returns its final snapshot.
func (m *Manager) Close(id string, force bool, grace time.Duration) (SessionInfo, error) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return SessionInfo{}, fmt.Errorf("unknown session %q", id)
	}
	s.Close(force, grace)
	return s.Info(), nil
}

// CloseAll terminates every session. It is used during shutdown.
func (m *Manager) CloseAll(force bool) {
	m.mu.Lock()
	m.closed = true
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.sessions = make(map[string]*Session)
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
	m.mu.Unlock()
	for _, v := range victims {
		v.s.Close(v.info.Running, 2*time.Second)
	}
}

type commandSpec struct {
	Command string
	Args    []string
	Shell   string
	Cwd     string
	Env     []string
	Direct  bool
}

func (m *Manager) buildCommand(spec commandSpec) (*exec.Cmd, string, string, error) {
	cwd, err := expandDir(spec.Cwd, m.cfg.Workdir)
	if err != nil {
		return nil, "", "", err
	}
	env, err := mergeEnv(os.Environ(), spec.Env)
	if err != nil {
		return nil, "", "", err
	}

	shellName := spec.Shell
	if strings.TrimSpace(shellName) == "" {
		shellName = "auto"
	}
	shellKind := "none"

	var cmd *exec.Cmd
	var display string

	if spec.Direct {
		if strings.TrimSpace(spec.Command) == "" {
			return nil, "", "", errors.New("command is required")
		}
		cmd = exec.Command(spec.Command, spec.Args...)
		display = formatArgv(spec.Command, spec.Args)
	} else {
		sh, err := shell.Resolve(shellName)
		if err != nil {
			return nil, "", "", err
		}
		shellKind = string(sh.Kind)
		if sh.Kind == shell.KindNone {
			if strings.TrimSpace(spec.Command) == "" {
				return nil, "", "", errors.New("command is required when shell is none")
			}
			cmd = exec.Command(spec.Command, spec.Args...)
			display = formatArgv(spec.Command, spec.Args)
		} else if spec.Command == "" {
			path, args := sh.SessionArgv()
			cmd = exec.Command(path, args...)
			display = string(sh.Kind) + " shell"
		} else {
			if len(spec.Args) > 0 {
				return nil, "", "", errors.New("args can only be used with shell=none; put the arguments in the command string")
			}
			path, args := sh.ExecArgv(spec.Command)
			cmd = exec.Command(path, args...)
			display = spec.Command
		}
	}

	cmd.Dir = cwd
	cmd.Env = env
	return cmd, display, shellKind, nil
}

func (m *Manager) startSession(cmd *exec.Cmd, display, shellKind string) (*Session, error) {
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
	s := newSession(newID(), cmd, display, shellKind, stdout, stderr)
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
	if cwd == "~" || strings.HasPrefix(cwd, "~/") || strings.HasPrefix(cwd, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if len(cwd) == 1 {
			cwd = home
		} else {
			cwd = filepath.Join(home, cwd[2:])
		}
	}
	if !filepath.IsAbs(cwd) {
		if base == "" {
			abs, err := filepath.Abs(cwd)
			if err != nil {
				return "", err
			}
			cwd = abs
		} else {
			cwd = filepath.Join(base, cwd)
		}
	}
	cwd = filepath.Clean(cwd)
	st, err := os.Stat(cwd)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", cwd)
	}
	return cwd, nil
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
