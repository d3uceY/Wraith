//go:build windows

package mcpserver

func testBothStreamsCommand() (string, string) {
	return "powershell", "Write-Output 'out-tool'; [Console]::Error.WriteLine('err-tool')"
}

func testFailCommand() (string, string) {
	return "powershell", "Write-Output 'out-before-fail'; exit 7"
}

func testLargeOutputCommand() (string, string) {
	return "powershell", "1..2000 | ForEach-Object { 'line-' + $_ + '-' + ('x' * 60) }"
}

func testJobCommand() (string, string) {
	return "powershell", "Write-Output 'job-out'; Start-Sleep -Milliseconds 300; Write-Output 'job-end'"
}

func testPromptJobCommand() (string, string) {
	return "powershell", "[Console]::Error.WriteLine('Password: '); Start-Sleep -Seconds 30"
}

func testLongJobCommand() (string, string) {
	return "powershell", "Write-Output 'job-ready'; Start-Sleep -Seconds 30"
}
