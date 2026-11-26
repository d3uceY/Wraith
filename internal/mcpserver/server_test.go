package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/d3uceY/Wraith/internal/terminal"
	"net/http"
	"net/http/httptest"
	"path/filepath"
)

func newTestServer(t *testing.T, tweak func(*Config)) *Server {
	t.Helper()
	cfg := Config{
		Listen:  "127.0.0.1:0",
		Path:    "/mcp",
		Workdir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if tweak != nil {
		tweak(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func newClient(t *testing.T, url string, opts ...transport.StreamableHTTPCOption) *client.Client {
	t.Helper()
	c, err := client.NewStreamableHttpClient(url, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "wraith-test", Version: "1.0.0"},
	}}
	mcpClientInit(ctx, t, c, init)
	return c
}

func mcpClientInit(ctx context.Context, t *testing.T, c *client.Client, init mcp.InitializeRequest) {
	t.Helper()
	if _, err := c.Initialize(ctx, init); err != nil {
		t.Fatalf("initialize: %v", err)
	}
}

func TestStreamableHTTPEndToEnd(t *testing.T) {
	s := newTestServer(t, nil)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := client.NewStreamableHttpClient(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "wraith-test", Version: "1.0.0"},
	}}); err != nil {
		t.Fatal(err)
	}

	listed, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"terminal_info", "terminal_exec", "file_read", "file_write", "job_start", "job_status", "job_list", "job_cancel", "terminal_open", "terminal_write", "terminal_read", "terminal_close", "terminal_list"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}

	info, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "terminal_info", Arguments: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	infoMap := structuredMap(t, info)
	platform, ok := infoMap["platform"].(map[string]any)
	if !ok || platform["os"] == "" {
		t.Fatalf("platform = %#v", infoMap["platform"])
	}

	execRes, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_exec",
		Arguments: map[string]any{"command": "echo wraith-e2e"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	execMap := structuredMap(t, execRes)
	if code, _ := execMap["exit_code"].(float64); code != 0 {
		t.Fatalf("exit = %v, result = %v", execMap["exit_code"], execMap)
	}
	if out, _ := execMap["stdout"].(string); !strings.Contains(out, "wraith-e2e") {
		t.Fatalf("stdout = %q", out)
	}

	textRes, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_exec",
		Arguments: map[string]any{"command": "echo text-e2e", "format": "text"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if textRes.StructuredContent != nil {
		t.Fatalf("format=text returned structured content: %#v", textRes.StructuredContent)
	}
	if !strings.Contains(textContent(textRes), "text-e2e") {
		t.Fatalf("text result = %q", textContent(textRes))
	}

	openRes, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_open",
		Arguments: map[string]any{"shell": "auto"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	openMap := structuredMap(t, openRes)
	sessionID, _ := openMap["session_id"].(string)
	if sessionID == "" {
		t.Fatalf("session id missing: %v", openMap)
	}
	outCursor := int64(0)
	errCursor := int64(0)
	if _, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_write",
		Arguments: map[string]any{"session_id": sessionID, "data": "echo session-e2e", "newline": true},
	}}); err != nil {
		t.Fatal(err)
	}
	var sessionOut string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		readRes, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
			Name: "terminal_read",
			Arguments: map[string]any{
				"session_id":    sessionID,
				"stdout_cursor": outCursor,
				"stderr_cursor": errCursor,
				"wait_ms":       500,
			},
		}})
		if err != nil {
			t.Fatal(err)
		}
		readMap := structuredMap(t, readRes)
		stdout, _ := readMap["stdout"].(map[string]any)
		sessionOut += stringField(stdout, "text")
		if text, _ := stdout["text"].(string); text != "" {
			outCursor = int64(numberField(stdout, "cursor"))
		}
		if strings.Contains(sessionOut, "session-e2e") {
			break
		}
	}
	if !strings.Contains(sessionOut, "session-e2e") {
		t.Fatalf("session output = %q", sessionOut)
	}
	if _, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_close",
		Arguments: map[string]any{"session_id": sessionID, "force": true},
	}}); err != nil {
		t.Fatal(err)
	}
	if s.Sessions() != 0 {
		t.Fatalf("sessions after close = %d", s.Sessions())
	}
}

func TestStreamableHTTPFilesAndJobs(t *testing.T) {
	s := newTestServer(t, nil)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := newClient(t, ts.URL+"/mcp")
	_ = ctx

	path := filepath.Join(t.TempDir(), "e2e.txt")
	res, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "file_write",
		Arguments: map[string]any{"path": path, "content": "e2e-file"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeMap := structuredMap(t, res)
	if written, _ := writeMap["bytes_written"].(float64); written != 8 {
		t.Fatalf("bytes_written = %v", writeMap["bytes_written"])
	}
	res, err = c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "file_read",
		Arguments: map[string]any{"path": path},
	}})
	if err != nil {
		t.Fatal(err)
	}
	readMap := structuredMap(t, res)
	if got, _ := readMap["text"].(string); got != "e2e-file" {
		t.Fatalf("file text = %q", got)
	}
	if got, _ := readMap["encoding"].(string); got != "text" {
		t.Fatalf("encoding = %q", got)
	}

	sh, command := testJobCommand()
	res, err = c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "job_start",
		Arguments: map[string]any{"command": command, "shell": sh},
	}})
	if err != nil {
		t.Fatal(err)
	}
	jobMap := structuredMap(t, res)
	jobID := stringField(jobMap, "job_id")
	if jobID == "" {
		t.Fatalf("job id missing: %v", jobMap)
	}
	var status map[string]any
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		res, err = c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
			Name:      "job_status",
			Arguments: map[string]any{"job_id": jobID, "wait_ms": 1000, "tail_lines": 5},
		}})
		if err != nil {
			t.Fatal(err)
		}
		status = structuredMap(t, res)
		if running, _ := status["running"].(bool); !running {
			break
		}
	}
	if running, _ := status["running"].(bool); running {
		t.Fatalf("job did not finish: %v", status)
	}
	if tail, _ := status["stdout_tail"].(string); !strings.Contains(tail, "job-end") {
		t.Fatalf("job tail = %q", tail)
	}
	if _, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      "terminal_close",
		Arguments: map[string]any{"session_id": jobID, "force": true},
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestServeShutdownClosesSessions(t *testing.T) {
	s := newTestServer(t, nil)
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.Serve(ctx) }()

	// Wait for the HTTP listener to answer before creating a session.
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + s.Addr() + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := s.tools.currentEndpoint(); got != s.Endpoint() {
		t.Fatalf("tool endpoint = %q, server endpoint = %q", got, s.Endpoint())
	}
	if _, err := s.manager.Open(context.Background(), terminal.OpenOptions{Shell: "auto"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not shut down")
	}
	if got := s.Sessions(); got != 0 {
		t.Fatalf("sessions after shutdown = %d", got)
	}
}

func TestRemoteBindRequiresToken(t *testing.T) {
	cfg := Config{Listen: "0.0.0.0:0", Workdir: t.TempDir(), Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if _, err := New(cfg); err == nil {
		t.Fatal("expected a remote bind without a token to be refused")
	}
	cfg.AllowRemote = true
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	cfg.AllowRemote = false
	cfg.Token = "secret"
	s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestStatelessTransport(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.StateLess = true })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := client.NewStreamableHttpClient(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "wraith-test", Version: "1.0.0"},
	}}); err != nil {
		t.Fatal(err)
	}
	res, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "terminal_info", Arguments: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	structuredMap(t, res)
}

func TestBearerToken(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.Token = "s3cret" })
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	unauth, err := client.NewStreamableHttpClient(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := unauth.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := unauth.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "wraith-test", Version: "1.0.0"},
	}}); err == nil {
		t.Fatal("expected initialization without a token to fail")
	}

	auth, err := client.NewStreamableHttpClient(ts.URL+"/mcp", transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer s3cret"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "wraith-test", Version: "1.0.0"},
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestHealthAndInfoAndNoSSE(t *testing.T) {
	s := newTestServer(t, nil)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, err = http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if body["transport"] != "streamable-http" {
		t.Fatalf("info = %v", body)
	}

	resp, err = http.Get(ts.URL + "/sse")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy /sse status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

func structuredMap(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %v", textContent(res))
	}
	m, ok := res.StructuredContent.(map[string]any)
	if !ok {
		b, _ := json.Marshal(res.StructuredContent)
		t.Fatalf("structured content is %T: %s", res.StructuredContent, b)
	}
	return m
}

func textContent(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func stringField(m map[string]any, key string) string  { s, _ := m[key].(string); return s }
func numberField(m map[string]any, key string) float64 { n, _ := m[key].(float64); return n }
