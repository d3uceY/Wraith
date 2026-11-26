//go:build !windows

package mcpserver

func testBothStreamsCommand() (string, string) {
	return "sh", "echo out-tool; echo err-tool >&2"
}

func testFailCommand() (string, string) {
	return "sh", "echo out-before-fail; exit 7"
}

func testLargeOutputCommand() (string, string) {
	return "sh", "i=0; while [ $i -lt 2000 ]; do echo \"line-$i-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\"; i=$((i+1)); done"
}

func testJobCommand() (string, string) {
	return "sh", "echo job-out; sleep 0.3; echo job-end"
}

func testPromptJobCommand() (string, string) {
	return "sh", "printf 'Password: ' >&2; sleep 30"
}

func testLongJobCommand() (string, string) {
	return "sh", "echo job-ready; sleep 30"
}
