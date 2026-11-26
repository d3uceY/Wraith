package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/d3uceY/Wraith/internal/terminal"
)

type fileReadResult struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	Offset     int64     `json:"offset"`
	NextOffset int64     `json:"next_offset"`
	Bytes      int       `json:"bytes"`
	EOF        bool      `json:"eof"`
	Encoding   string    `json:"encoding"`
	Text       string    `json:"text,omitempty"`
	Base64     string    `json:"base64,omitempty"`
	ModifiedAt time.Time `json:"modified_at"`
}

func (t *Tools) handleFileRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, errRes := requireString(req, "path")
	if errRes != nil {
		return errRes, nil
	}
	encoding := strings.ToLower(strings.TrimSpace(req.GetString("encoding", "auto")))
	switch encoding {
	case "auto", "text", "base64":
	default:
		return mcp.NewToolResultError("encoding must be auto, text or base64"), nil
	}
	offset := int64(req.GetInt("offset", 0))
	if offset < 0 {
		offset = 0
	}
	maxBytes := req.GetInt("max_bytes", defaultFileReadBytes)
	if maxBytes < 1 {
		maxBytes = 1
	}
	if maxBytes > maxFileReadBytes {
		maxBytes = maxFileReadBytes
	}
	resolved, err := t.resolvePath(path)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if info.IsDir() {
		return mcp.NewToolResultError(fmt.Sprintf("%s is a directory; use terminal_exec with ls or dir to list it", resolved)), nil
	}
	if !info.Mode().IsRegular() {
		return mcp.NewToolResultError(fmt.Sprintf("%s is not a regular file", resolved)), nil
	}
	size := info.Size()
	if offset > size {
		offset = size
	}
	f, err := os.Open(resolved)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer f.Close()

	buf := make([]byte, maxBytes)
	n, readErr := f.ReadAt(buf, offset)
	if readErr != nil && readErr != io.EOF {
		return mcp.NewToolResultError(fmt.Sprintf("reading %s: %v", resolved, readErr)), nil
	}
	data := buf[:n]
	rawOffset := offset
	rawEnd := rawOffset + int64(n)
	start := rawOffset
	// Align an arbitrary offset to a character boundary. Callers normally use
	// next_offset, but an offset that lands inside a rune should still work.
	if encoding != "base64" {
		skipped := 0
		for len(data) > 0 && !utf8.RuneStart(data[0]) && skipped < utf8.UTFMax-1 {
			data = data[1:]
			skipped++
		}
		start += int64(skipped)
	}
	atEOF := rawEnd >= size
	if encoding != "base64" && !atEOF {
		// Do not split a rune across two pages; the caller resumes at
		// next_offset, which must stay on a character boundary.
		data = trimIncompleteRune(data)
	}
	switch encoding {
	case "auto":
		if len(data) == 0 && n > 0 {
			data, start, encoding = buf[:n], rawOffset, "base64"
		} else if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			data, start, encoding = buf[:n], rawOffset, "base64"
		} else {
			encoding = "text"
		}
	case "text":
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return mcp.NewToolResultError(fmt.Sprintf("%s is not valid UTF-8 text; use encoding=auto or encoding=base64", resolved)), nil
		}
		if len(data) == 0 && n > 0 {
			return mcp.NewToolResultError("max_bytes is too small to hold one character; increase it or use encoding=base64"), nil
		}
	}
	next := rawEnd
	if encoding != "base64" {
		next = start + int64(len(data))
	}
	out := fileReadResult{
		Path:       resolved,
		Size:       size,
		Offset:     start,
		NextOffset: next,
		Bytes:      len(data),
		EOF:        next >= size,
		Encoding:   encoding,
		ModifiedAt: info.ModTime(),
	}
	content := ""
	if encoding == "base64" {
		out.Base64 = base64.StdEncoding.EncodeToString(data)
		content = out.Base64
	} else {
		out.Text = string(data)
		content = out.Text
	}
	return mcp.NewToolResultStructured(out, content), nil
}

// trimIncompleteRune drops a partial UTF-8 sequence at the end of data when
// the last rune was cut by the read boundary.
func trimIncompleteRune(data []byte) []byte {
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return data[:i]
			}
			return data
		}
	}
	return data
}

type fileWriteResult struct {
	Path         string `json:"path"`
	BytesWritten int    `json:"bytes_written"`
	Size         int64  `json:"size"`
	Created      bool   `json:"created"`
	Appended     bool   `json:"appended"`
}

func (t *Tools) handleFileWrite(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, errRes := requireString(req, "path")
	if errRes != nil {
		return errRes, nil
	}
	args := req.GetArguments()
	text, hasText := args["content"].(string)
	encoded, hasB64 := args["content_base64"].(string)
	switch {
	case hasText && hasB64:
		return mcp.NewToolResultError("provide content or content_base64, not both"), nil
	case !hasText && !hasB64:
		return mcp.NewToolResultError("provide content or content_base64"), nil
	}
	var data []byte
	if hasB64 {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("content_base64 is not valid base64: %v", err)), nil
		}
		data = decoded
	} else {
		data = []byte(text)
	}
	if len(data) > maxFileWriteBytes {
		return mcp.NewToolResultError(fmt.Sprintf("content is %d bytes; the limit is %d", len(data), maxFileWriteBytes)), nil
	}
	resolved, err := t.resolvePath(path)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	appendMode := req.GetBool("append", false)
	createDirs := req.GetBool("create_dirs", true)

	created := false
	if info, statErr := os.Stat(resolved); statErr == nil {
		if info.IsDir() {
			return mcp.NewToolResultError(fmt.Sprintf("%s is a directory", resolved)), nil
		}
		if !info.Mode().IsRegular() {
			return mcp.NewToolResultError(fmt.Sprintf("%s is not a regular file", resolved)), nil
		}
	} else if os.IsNotExist(statErr) {
		created = true
		parent := filepath.Dir(resolved)
		if createDirs {
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		} else if _, parentErr := os.Stat(parent); os.IsNotExist(parentErr) {
			return mcp.NewToolResultError(fmt.Sprintf("parent directory %s does not exist; pass create_dirs=true", parent)), nil
		}
	} else {
		return mcp.NewToolResultError(statErr.Error()), nil
	}

	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(resolved, flags, 0o644)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	written, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return mcp.NewToolResultError(fmt.Sprintf("writing %s: %v", resolved, writeErr)), nil
	}
	if closeErr != nil {
		return mcp.NewToolResultError(fmt.Sprintf("closing %s: %v", resolved, closeErr)), nil
	}
	var finalSize int64
	if st, statErr := os.Stat(resolved); statErr == nil {
		finalSize = st.Size()
	}
	out := fileWriteResult{
		Path:         resolved,
		BytesWritten: written,
		Size:         finalSize,
		Created:      created,
		Appended:     appendMode,
	}
	verb := "wrote"
	if appendMode {
		verb = "appended"
	}
	textOut := fmt.Sprintf("%s %d bytes to %s (%d bytes on disk)", verb, written, resolved, finalSize)
	return mcp.NewToolResultStructured(out, textOut), nil
}

func (t *Tools) resolvePath(path string) (string, error) {
	return terminal.ResolvePath(path, t.manager.Workdir())
}
