package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/d3uceY/Wraith/internal/mcpserver"
	"github.com/d3uceY/Wraith/internal/tray"
	"github.com/d3uceY/Wraith/internal/version"
)

type serveOptions struct {
	listen      string
	path        string
	token       string
	workdir     string
	tray        bool
	stateless   bool
	allowRemote bool
	maxSessions int
	bufferBytes int
	execTimeout time.Duration
	sessionTTL  time.Duration
	exitedTTL   time.Duration
	logLevel    string
}

func newServeCmd() *cobra.Command {
	opts := &serveOptions{}
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the MCP server",
		Long: "Start Wraith's MCP server on a streamable HTTP endpoint. The default " +
			"bind is loopback-only; a non-loopback bind requires a bearer token unless " +
			"--allow-remote is passed explicitly.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd, *opts)
		},
	}
	addServeFlags(cmd, opts, false)
	return cmd
}

func newTrayCmd() *cobra.Command {
	opts := &serveOptions{}
	cmd := &cobra.Command{
		Use:   "tray",
		Short: "Run the MCP server with a system tray icon",
		Long: "Start the MCP server and keep Wraith in the notification area. " +
			"If the desktop has no usable tray, Wraith logs a warning and keeps serving headless.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd, *opts)
		},
	}
	addServeFlags(cmd, opts, true)
	return cmd
}

func addServeFlags(cmd *cobra.Command, opts *serveOptions, trayDefault bool) {
	f := cmd.Flags()
	f.StringVar(&opts.listen, "listen", envOr("WRAITH_LISTEN", mcpserver.DefaultListen), "address to listen on (host:port)")
	f.StringVar(&opts.path, "path", envOr("WRAITH_PATH", mcpserver.DefaultPath), "MCP endpoint path")
	f.StringVar(&opts.token, "token", os.Getenv("WRAITH_TOKEN"), "bearer token required on the MCP endpoint (default: none)")
	f.StringVar(&opts.workdir, "workdir", envOr("WRAITH_WORKDIR", ""), "default working directory for sessions (default: current directory)")
	f.BoolVar(&opts.tray, "tray", trayDefault, "show a system tray icon")
	f.BoolVar(&opts.stateless, "stateless", false, "run the streamable HTTP transport without MCP session IDs")
	f.BoolVar(&opts.allowRemote, "allow-remote", false, "allow a non-loopback bind without a token (not recommended)")
	f.IntVar(&opts.maxSessions, "max-sessions", 32, "maximum number of live terminal sessions")
	f.IntVar(&opts.bufferBytes, "buffer-bytes", 1<<20, "stdout/stderr bytes retained per session")
	f.DurationVar(&opts.execTimeout, "exec-timeout", 30*time.Second, "default timeout for terminal_exec")
	f.DurationVar(&opts.sessionTTL, "session-ttl", time.Hour, "close a running session after this much inactivity")
	f.DurationVar(&opts.exitedTTL, "exited-ttl", 10*time.Minute, "forget an exited session after this long")
	f.StringVar(&opts.logLevel, "log-level", envOr("WRAITH_LOG_LEVEL", "info"), "debug, info, warn or error")
}

func runServe(cmd *cobra.Command, opts serveOptions) error {
	logger, err := newLogger(opts.logLevel)
	if err != nil {
		return err
	}
	srv, err := mcpserver.New(mcpserver.Config{
		Listen:      opts.listen,
		Path:        opts.path,
		Token:       opts.token,
		Workdir:     opts.workdir,
		AllowRemote: opts.allowRemote,
		StateLess:   opts.stateless,
		MaxSessions: opts.maxSessions,
		BufferBytes: opts.bufferBytes,
		ExecTimeout: opts.execTimeout,
		IdleTimeout: opts.sessionTTL,
		ExitedTTL:   opts.exitedTTL,
		Version:     version.Version,
		Logger:      logger,
	})
	if err != nil {
		return err
	}
	if err := srv.Listen(); err != nil {
		return err
	}
	defer srv.Close()

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "wraith %s\n", version.Version)
	fmt.Fprintf(out, "MCP          %s\n", srv.Endpoint())
	fmt.Fprintf(out, "Transport    streamable HTTP (no legacy SSE)\n")
	if srv.AuthRequired() {
		fmt.Fprintf(out, "Auth         bearer token required\n")
	} else {
		fmt.Fprintf(out, "Auth         none (loopback only)\n")
	}
	fmt.Fprintf(out, "Workdir      %s\n", srv.Workdir())
	fmt.Fprintf(out, "Tray         %s\n", onOff(opts.tray))
	if opts.allowRemote && !srv.AuthRequired() {
		fmt.Fprintf(out, "WARNING      listening remotely without authentication\n")
	}
	fmt.Fprintf(out, "Press Ctrl+C to stop.\n\n")

	baseCtx := cmd.Context()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, stop := signal.NotifyContext(baseCtx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	if opts.tray {
		return serveWithTray(ctx, stop, srv, opts, logger, out)
	}
	return srv.Serve(ctx)
}

func serveWithTray(ctx context.Context, stop func(), srv *mcpserver.Server, opts serveOptions, logger *slog.Logger, out io.Writer) error {
	trayStop := make(chan struct{})
	trayErr := make(chan error, 1)
	trayDone := make(chan struct{})
	go func() {
		defer close(trayDone)
		trayErr <- tray.Run(tray.Options{
			Version:      version.Version,
			Endpoint:     srv.Endpoint(),
			StatusURL:    statusURL(srv.Endpoint(), srv.Path()),
			Workdir:      srv.Workdir(),
			Auth:         srv.AuthRequired(),
			SessionCount: srv.Sessions,
			JobCount:     srv.Jobs,
			OnQuit:       stop,
			OnReady: func() {
				fmt.Fprintln(out, "Tray icon ready.")
			},
			Stop: trayStop,
		})
	}()

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx) }()

	var runErr error
	trayRunning := true
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case err := <-serveErr:
			runErr = err
			break loop
		case err := <-trayErr:
			trayRunning = false
			if err != nil {
				logger.Warn("tray unavailable; serving headless", "err", err)
				trayErr = nil
				continue
			}
			stop()
			break loop
		}
	}

	stop()
	close(trayStop)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		logger.Warn("shutdown", "err", err)
	}
	if trayRunning {
		select {
		case <-trayDone:
		case <-time.After(3 * time.Second):
		}
	}
	select {
	case err := <-serveErr:
		if runErr == nil && err != nil {
			runErr = err
		}
	case <-time.After(2 * time.Second):
	}
	return runErr
}

func statusURL(endpoint, mcpPath string) string {
	base := strings.TrimSuffix(endpoint, mcpPath)
	return strings.TrimRight(base, "/") + "/"
}

func newLogger(level string) (*slog.Logger, error) {
	var l slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		l = slog.LevelDebug
	case "", "info":
		l = slog.LevelInfo
	case "warn", "warning":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		return nil, fmt.Errorf("invalid --log-level %q; use debug, info, warn or error", level)
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l})), nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
