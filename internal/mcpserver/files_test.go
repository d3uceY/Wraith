package mcpserver

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileWriteReadText(t *testing.T) {
	tools := newTestTools(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	content := "héllo wraith" + string(rune(10)) + "second line" + string(rune(10))

	res, err := call(tools.handleFileWrite, map[string]any{"path": path, "content": content})
	if err != nil || res.IsError {
		t.Fatalf("write: %v %v", err, textContent(res))
	}
	wrote := res.StructuredContent.(fileWriteResult)
	if wrote.BytesWritten != len(content) || wrote.Size != int64(len(content)) || !wrote.Created || wrote.Appended {
		t.Fatalf("write result = %+v", wrote)
	}
	if wrote.Path != path {
		t.Fatalf("path = %q, want %q", wrote.Path, path)
	}

	res, err = call(tools.handleFileRead, map[string]any{"path": path})
	if err != nil || res.IsError {
		t.Fatalf("read: %v %v", err, textContent(res))
	}
	read := res.StructuredContent.(fileReadResult)
	if read.Encoding != "text" || read.Text != content || read.Base64 != "" {
		t.Fatalf("read = %+v", read)
	}
	if read.Bytes != len(content) || read.NextOffset != int64(len(content)) || !read.EOF {
		t.Fatalf("read geometry = %+v", read)
	}
	if got := textContent(res); got != content {
		t.Fatalf("text content = %q", got)
	}
}

func TestFileBinaryRoundTrip(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "blob.bin")
	data := []byte{0x00, 0x01, 0xff, 0xfe, 'a', 'b', 0x00}
	res, err := call(tools.handleFileWrite, map[string]any{
		"path":           path,
		"content_base64": base64.StdEncoding.EncodeToString(data),
	})
	if err != nil || res.IsError {
		t.Fatalf("write: %v %v", err, textContent(res))
	}
	res, err = call(tools.handleFileRead, map[string]any{"path": path})
	if err != nil || res.IsError {
		t.Fatalf("read: %v %v", err, textContent(res))
	}
	read := res.StructuredContent.(fileReadResult)
	if read.Encoding != "base64" {
		t.Fatalf("encoding = %q", read.Encoding)
	}
	got, err := base64.StdEncoding.DecodeString(read.Base64)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("round trip = %v, want %v", got, data)
	}
	if textContent(res) != read.Base64 {
		t.Fatalf("text content is not the base64 payload")
	}
}

func TestFileReadPagination(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "big.txt")
	content := strings.Repeat("0123456789", 30)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	offset := 0
	for i := 0; i < 20; i++ {
		res, err := call(tools.handleFileRead, map[string]any{
			"path":      path,
			"offset":    offset,
			"max_bytes": 40,
		})
		if err != nil || res.IsError {
			t.Fatalf("read: %v %v", err, textContent(res))
		}
		read := res.StructuredContent.(fileReadResult)
		got.WriteString(read.Text)
		if read.EOF {
			break
		}
		if read.NextOffset <= int64(offset) {
			t.Fatalf("no progress at offset %d: %+v", offset, read)
		}
		offset = int(read.NextOffset)
	}
	if got.String() != content {
		t.Fatalf("paged content = %q", got.String())
	}
}

func TestFileReadDoesNotSplitRunes(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "unicode.txt")
	content := strings.Repeat("é", 100)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	offset := 0
	for i := 0; i < 50; i++ {
		res, err := call(tools.handleFileRead, map[string]any{
			"path":      path,
			"offset":    offset,
			"max_bytes": 101,
		})
		if err != nil || res.IsError {
			t.Fatalf("read: %v %v", err, textContent(res))
		}
		read := res.StructuredContent.(fileReadResult)
		if read.Encoding != "text" {
			t.Fatalf("encoding = %q", read.Encoding)
		}
		got.WriteString(read.Text)
		if read.EOF {
			break
		}
		offset = int(read.NextOffset)
	}
	if got.String() != content {
		t.Fatalf("unicode paging = %q", got.String())
	}
}

func TestFileReadOffsetPastEnd(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "small.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := call(tools.handleFileRead, map[string]any{"path": path, "offset": 999})
	if err != nil || res.IsError {
		t.Fatalf("read: %v %v", err, textContent(res))
	}
	read := res.StructuredContent.(fileReadResult)
	if read.Offset != 3 || read.Bytes != 0 || !read.EOF || read.NextOffset != 3 {
		t.Fatalf("read = %+v", read)
	}
}

func TestFileRelativePath(t *testing.T) {
	tools := newTestTools(t)
	name := "relative-notes.txt"
	res, err := call(tools.handleFileWrite, map[string]any{"path": name, "content": "relative-content"})
	if err != nil || res.IsError {
		t.Fatalf("write: %v %v", err, textContent(res))
	}
	wrote := res.StructuredContent.(fileWriteResult)
	want := filepath.Join(tools.manager.Workdir(), name)
	if wrote.Path != want {
		t.Fatalf("path = %q, want %q", wrote.Path, want)
	}
	res, err = call(tools.handleFileRead, map[string]any{"path": name})
	if err != nil || res.IsError {
		t.Fatalf("read: %v %v", err, textContent(res))
	}
	if got := textContent(res); got != "relative-content" {
		t.Fatalf("content = %q", got)
	}
}

func TestFileReadAlignsOffsetToRune(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "runes.txt")
	content := strings.Repeat("é", 10)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := call(tools.handleFileRead, map[string]any{
		"path":      path,
		"offset":    1,
		"encoding":  "text",
		"max_bytes": 1024,
	})
	if err != nil || res.IsError {
		t.Fatalf("read: %v %v", err, textContent(res))
	}
	read := res.StructuredContent.(fileReadResult)
	if read.Offset != 2 {
		t.Fatalf("offset = %d, want 2", read.Offset)
	}
	if read.Text != strings.Repeat("é", 9) {
		t.Fatalf("text = %q", read.Text)
	}
	if !read.EOF || read.NextOffset != int64(len(content)) {
		t.Fatalf("geometry = %+v", read)
	}
}

func TestFileReadBinaryProgress(t *testing.T) {
	tools := newTestTools(t)
	path := filepath.Join(t.TempDir(), "blob-progress.bin")
	original := []byte{0x80, 0x81, 0x82, 0x00, 0xff}
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	var got []byte
	offset := 0
	for i := 0; i < 10; i++ {
		res, err := call(tools.handleFileRead, map[string]any{
			"path":      path,
			"offset":    offset,
			"max_bytes": 2,
			"encoding":  "auto",
		})
		if err != nil || res.IsError {
			t.Fatalf("read: %v %v", err, textContent(res))
		}
		read := res.StructuredContent.(fileReadResult)
		if read.Encoding != "base64" {
			t.Fatalf("encoding = %q", read.Encoding)
		}
		chunk, err := base64.StdEncoding.DecodeString(read.Base64)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, chunk...)
		if read.NextOffset <= int64(offset) {
			t.Fatalf("no progress at %d: %+v", offset, read)
		}
		offset = int(read.NextOffset)
		if read.EOF {
			break
		}
	}
	if string(got) != string(original) {
		t.Fatalf("got %v, want %v", got, original)
	}
}
func TestFileReadErrors(t *testing.T) {
	tools := newTestTools(t)
	dir := t.TempDir()
	binary := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(binary, []byte{0xff, 0xfe, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	text := filepath.Join(dir, "text.txt")
	if err := os.WriteFile(text, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []map[string]any{
		{"path": filepath.Join(dir, "missing.txt")},
		{"path": dir},
		{"path": binary, "encoding": "text"},
		{"path": text, "encoding": "xml"},
	}
	for _, args := range cases {
		res, err := call(tools.handleFileRead, args)
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("expected a tool error for %v", args)
		}
	}
}

func TestFileWriteAppendAndDirs(t *testing.T) {
	tools := newTestTools(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "out.txt")
	res, err := call(tools.handleFileWrite, map[string]any{"path": path, "content": "one"})
	if err != nil || res.IsError {
		t.Fatalf("write: %v %v", err, textContent(res))
	}
	if !res.StructuredContent.(fileWriteResult).Created {
		t.Fatal("expected created=true")
	}
	res, err = call(tools.handleFileWrite, map[string]any{"path": path, "content": "-two", "append": true})
	if err != nil || res.IsError {
		t.Fatalf("append: %v %v", err, textContent(res))
	}
	appended := res.StructuredContent.(fileWriteResult)
	if !appended.Appended || appended.Created || appended.Size != 7 {
		t.Fatalf("append result = %+v", appended)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "one-two" {
		t.Fatalf("file = %q", data)
	}

	missingParent := filepath.Join(dir, "absent", "out.txt")
	res, err = call(tools.handleFileWrite, map[string]any{"path": missingParent, "content": "x", "create_dirs": false})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected a missing parent directory to be rejected")
	}
}

func TestFileWriteErrors(t *testing.T) {
	tools := newTestTools(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")
	cases := []map[string]any{
		{"path": path},
		{"path": path, "content": "x", "content_base64": "eA=="},
		{"path": path, "content_base64": "not-base64!!"},
		{"path": dir, "content": "x"},
	}
	for _, args := range cases {
		res, err := call(tools.handleFileWrite, args)
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("expected a tool error for %v", args)
		}
	}
}

func TestExecOutputFileThenRead(t *testing.T) {
	tools := newTestTools(t)
	target := filepath.Join(t.TempDir(), "exec-out.txt")
	res, err := call(tools.handleExec, map[string]any{
		"command":     "echo exec-file-out",
		"format":      "text",
		"output_file": target,
	})
	if err != nil || res.IsError {
		t.Fatalf("exec: %v %v", err, textContent(res))
	}
	text := textContent(res)
	if !strings.Contains(text, "stdout -> "+target) {
		t.Fatalf("text = %q", text)
	}
	if strings.Contains(text, "exec-file-out") {
		t.Fatalf("stdout should not be inlined with output_file: %q", text)
	}
	readRes, err := call(tools.handleFileRead, map[string]any{"path": target})
	if err != nil || readRes.IsError {
		t.Fatalf("read: %v %v", err, textContent(readRes))
	}
	if !strings.Contains(textContent(readRes), "exec-file-out") {
		t.Fatalf("file = %q", textContent(readRes))
	}
}
