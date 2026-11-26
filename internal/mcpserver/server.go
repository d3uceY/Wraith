package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	mcpgo "github.com/mark3labs/mcp-go/server"

	"github.com/d3uceY/Wraith/internal/terminal"
)

const (
	DefaultListen = "127.0.0.1:7799"
	DefaultPath   = "/mcp"
)

// Config describes the HTTP MCP server.
type Config struct {
	Listen      string
	Path        string
	Token       string
	Workdir     string
	AllowRemote bool
	StateLess   bool
	MaxSessions int
	BufferBytes int
	ExecTimeout time.Duration
	IdleTimeout time.Duration
	ExitedTTL   time.Duration
	Version     string
	Logger      *slog.Logger
}

// Server is the wraith MCP server: streamable HTTP, tools, auth and health.
type Server struct {
	cfg     Config
	logger  *slog.Logger
	manager *terminal.Manager
	tools   *Tools
	mcp     *mcpgo.MCPServer
	stream  *mcpgo.StreamableHTTPServer
	http    *http.Server
	handler http.Handler

	started time.Time

	mu       sync.RWMutex
	ln       net.Listener
	addr     string
	endpoint string

	sweepCancel context.CancelFunc

	shutdownOnce sync.Once
	shutdownErr  error
}

// New builds the server and its tool surface. It does not bind a socket; call
// Listen (or Serve) for that.
func New(cfg Config) (*Server, error) {
	if strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = DefaultListen
	}
	cfg.Path = endpointPath(cfg.Path)
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if !isLoopbackListen(cfg.Listen) && !cfg.AllowRemote && cfg.Token == "" {
		return nil, fmt.Errorf("refusing to listen on non-loopback address %q without a bearer token; pass --token, or --allow-remote to override", cfg.Listen)
	}

	manager, err := terminal.NewManager(terminal.Config{
		Workdir:     cfg.Workdir,
		MaxSessions: cfg.MaxSessions,
		BufferBytes: cfg.BufferBytes,
		ExecTimeout: cfg.ExecTimeout,
		IdleTimeout: cfg.IdleTimeout,
		ExitedTTL:   cfg.ExitedTTL,
	})
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg:      cfg,
		logger:   cfg.Logger,
		manager:  manager,
		started:  time.Now(),
		endpoint: endpointFor(cfg.Listen, cfg.Path),
	}
	tools := newTools(manager, cfg.Version, cfg.Token != "", s.endpoint)
	s.tools = tools
	sweepCtx, sweepCancel := context.WithCancel(context.Background())
	s.sweepCancel = sweepCancel
	go manager.RunSweeper(sweepCtx)

	instructions := `Wraith gives you a real terminal on the host machine.
Call terminal_info once to learn the OS, architecture, default shell and working directory.
For a single command use terminal_exec; format=text returns plain output, output_file writes the complete stream to a host file, and script runs a multi-line body with no quoting layer.
For long or non-blocking work use job_start, then job_status for a tail and job_cancel to stop it; a job id also works with terminal_read and terminal_close.
Use file_read and file_write to move files between the wraith host and your own host.
For interactive work use terminal_open, send input with terminal_write (newline=true submits a line), and collect output with terminal_read. Pass the returned stdout_cursor and stderr_cursor back on the next read so you only receive new bytes.
Commands run with the same permissions as the user who started wraith. There is no sandbox: inspect before you delete, and prefer read-only commands when you are unsure.
The transport is MCP streamable HTTP. There is no legacy SSE endpoint.`

	s.mcp = mcpgo.NewMCPServer(
		"wraith",
		cfg.Version,
		mcpgo.WithInstructions(instructions),
		mcpgo.WithToolCapabilities(false),
		mcpgo.WithRecovery(),
	)
	tools.Register(s.mcp)

	s.stream = mcpgo.NewStreamableHTTPServer(
		s.mcp,
		mcpgo.WithEndpointPath(cfg.Path),
		mcpgo.WithStateLess(cfg.StateLess),
		mcpgo.WithMaxRequestBodyBytes(16<<20),
		mcpgo.WithSessionIdleTTL(30*time.Minute),
		mcpgo.WithStreamableHTTPLogger(cfg.Logger),
	)

	mux := http.NewServeMux()
	mcpHandler := http.Handler(s.stream)
	if cfg.Token != "" {
		mcpHandler = bearerAuth(mcpHandler, cfg.Token)
	}
	mux.Handle(cfg.Path, mcpHandler)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/", s.handleInfo)
	s.handler = recoverHTTP(withSecurityHeaders(mux), cfg.Logger)
	s.http = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	return s, nil
}

// Listen binds the configured address and computes the advertised endpoint.
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return nil
	}
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	s.ln = ln
	s.addr = ln.Addr().String()
	s.endpoint = endpointFor(s.addr, s.cfg.Path)
	s.tools.setEndpoint(s.endpoint)
	s.logger.Info("wraith listening",
		"endpoint", s.endpoint,
		"auth", s.cfg.Token != "",
		"workdir", s.manager.Workdir(),
	)
	return nil
}

// Serve binds if needed and blocks until the context is canceled or the
// listener fails.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Listen(); err != nil {
		return err
	}
	s.mu.RLock()
	ln := s.ln
	s.mu.RUnlock()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.Shutdown(shutdownCtx); err != nil {
				s.logger.Warn("shutdown", "err", err)
			}
		case <-done:
		}
	}()

	err := s.http.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops the MCP sessions, terminates terminal sessions, and drains
// the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() {
		if s.sweepCancel != nil {
			s.sweepCancel()
		}
		// Cancel any long-lived MCP streams first so http.Shutdown is not
		// waiting on a handler that is waiting on a terminal.
		if s.stream != nil {
			_ = s.stream.Shutdown(ctx)
		}
		s.manager.CloseAll(true)
		if s.http != nil {
			if err := s.http.Shutdown(ctx); err != nil {
				s.shutdownErr = err
			}
		}
		s.logger.Info("wraith stopped")
	})
	return s.shutdownErr
}

// Close is a test-friendly shutdown with a bounded grace period.
func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.Shutdown(ctx)
}

// Handler returns the complete HTTP handler, including /mcp, /healthz and /.
func (s *Server) Handler() http.Handler { return s.handler }

// Endpoint is the URL an MCP client should connect to.
func (s *Server) Endpoint() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.endpoint
}

// Addr is the bound TCP address, or the configured address before Listen.
func (s *Server) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.addr != "" {
		return s.addr
	}
	return s.cfg.Listen
}

// AuthRequired reports whether the MCP endpoint requires a bearer token.
func (s *Server) AuthRequired() bool { return s.cfg.Token != "" }

// Sessions is the number of tracked persistent terminal sessions.
func (s *Server) Sessions() int { return s.manager.SessionCount() }

// Jobs is the number of tracked background jobs.
func (s *Server) Jobs() int { return s.manager.JobCount() }

// Workdir is the default working directory for terminal sessions.
func (s *Server) Workdir() string { return s.manager.Workdir() }

// Path is the public MCP endpoint path.
func (s *Server) Path() string { return s.cfg.Path }

// Uptime is how long this server has been alive.
func (s *Server) Uptime() time.Duration { return time.Since(s.started) }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"name":          "wraith",
		"version":       s.cfg.Version,
		"uptime_ms":     s.Uptime().Milliseconds(),
		"sessions":      s.manager.SessionCount(),
		"jobs":          s.manager.JobCount(),
		"auth_required": s.AuthRequired(),
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if path.Clean(r.URL.Path) != "/" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":          "wraith",
		"version":       s.cfg.Version,
		"description":   "A terminal for AI agents, over MCP streamable HTTP.",
		"transport":     "streamable-http",
		"endpoint":      s.Endpoint(),
		"path":          s.cfg.Path,
		"auth_required": s.AuthRequired(),
		"health":        "/healthz",
		"tools":         []string{"terminal_info", "terminal_exec", "file_read", "file_write", "job_start", "job_status", "job_list", "job_cancel", "terminal_open", "terminal_write", "terminal_read", "terminal_close", "terminal_list"},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func recoverHTTP(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic serving request", "path", r.URL.Path, "panic", rec)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func bearerAuth(next http.Handler, token string) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		got, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="wraith"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing or invalid bearer token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func endpointFor(listen, endpoint string) string {
	hostport := listen
	host, port, err := net.SplitHostPort(listen)
	if err == nil {
		switch host {
		case "", "0.0.0.0", "::", "[::]":
			host = "127.0.0.1"
		}
		if strings.Contains(host, ":") {
			host = "[" + strings.Trim(host, "[]") + "]"
		}
		hostport = host + ":" + port
	}
	return "http://" + hostport + endpoint
}

func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
