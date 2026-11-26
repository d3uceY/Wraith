package terminal

import (
	"regexp"
	"strings"
	"unicode"
)

// A prompt is the last line of output when a program stops to ask for input.
// The patterns are deliberately narrow: a command that merely goes quiet must
// never be mistaken for one that is waiting, because terminal_exec ends such a
// call and terminates the process tree.
var promptPatterns = []*regexp.Regexp{
	// Enter passphrase for key 'C:\Users\me\.ssh\id_rsa':
	// Password:, Username:, PIN:, Token:
	regexp.MustCompile("(?i)\\b(passphrase|password|passcode|pass code|username|user name|login|account|pin|secret|token|key file|private key)\\b.{0,200}:\\s*$"),
	// Enter the destination folder: / Type a value:
	regexp.MustCompile("(?i)^\\s*(enter|type|input|provide)\\b.{0,200}:\\s*$"),
	// Are you sure? / Do you want to continue? / Overwrite?
	regexp.MustCompile("(?i)(are you sure|do you want to|would you like|proceed\\?|continue\\?|overwrite\\?|replace\\?|delete\\?|quit\\?).{0,200}$"),
	// [y/n], [Y/N], (yes/no)
	regexp.MustCompile("(?i)[\\[(]\\s*(y|yes|n|no)\\s*/\\s*(y|yes|n|no)\\s*[\\])]\\s*$"),
	// Press any key to continue / Hit Enter
	regexp.MustCompile("(?i)^\\s*(press|hit)\\b.{0,120}\\b(any key|enter|return)\\b.{0,60}$"),
	// PowerShell's ExecutionPolicy prompt: ... [Y] Yes [N] No [A] Yes to All
	regexp.MustCompile("(?i)\\[[a-z]\\]\\s+(yes|no|all|help)\\b.{0,80}$"),
}

// ansiEscape matches CSI sequences such as ESC[1;32m.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// lastPromptLine returns the final non-blank line of b when it looks like a
// program asking for input.
func lastPromptLine(b []byte) (string, bool) {
	if len(b) == 0 {
		return "", false
	}
	trimmed := strings.TrimRightFunc(string(b), unicode.IsSpace)
	if trimmed == "" {
		return "", false
	}
	line := stripANSI(lastLine([]byte(trimmed)))
	line = strings.TrimSpace(line)
	if line == "" {
		return "", false
	}
	// A prompt is short. A long log line that happens to end in a colon is not.
	if len([]rune(line)) > 300 {
		return "", false
	}
	for _, pattern := range promptPatterns {
		if pattern.MatchString(line) {
			return line, true
		}
	}
	return "", false
}

// promptFrom inspects the stream written last. A prompt only counts when it is
// the newest output: anything printed after it means the program moved on.
func promptFrom(stdout, stderr *Capture) (string, bool) {
	so, se := stdout.LastWrite(), stderr.LastWrite()
	switch {
	case se.After(so):
		return lastPromptLine(stderr.Tail(2048))
	case so.After(se):
		return lastPromptLine(stdout.Tail(2048))
	default:
		if prompt, ok := lastPromptLine(stderr.Tail(2048)); ok {
			return prompt, true
		}
		return lastPromptLine(stdout.Tail(2048))
	}
}

// lastLine returns the text after the last newline or carriage return: a
// progress bar that rewrites one line with \r still ends on its final state.
func lastLine(b []byte) string {
	s := string(b)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	return ansiEscape.ReplaceAllString(s, "")
}

// lastLines keeps the last n logical lines of b, normalising CRLF and lone CR
// to LF, and trims trailing blank lines. A non-positive n means "no lines".
func lastLines(b []byte, n int) string {
	if n <= 0 || len(b) == 0 {
		return ""
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
