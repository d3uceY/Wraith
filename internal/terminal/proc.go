package terminal

// process is the platform-specific handle used to signal a session's process
// tree. Windows uses a job object; Unix signals the process group.
type process interface {
	// Graceful asks the process to exit and lets it clean up. Unix sends
	// SIGTERM; Windows tries Ctrl+Break and falls back to terminating the job.
	Graceful() error
	// Interrupt is the stronger "stop now" request (SIGINT / Ctrl+Break).
	Interrupt() error
	// Terminate ends the process tree without a grace period on platforms
	// where that distinction matters.
	Terminate() error
	// Kill is SIGKILL / TerminateJobObject.
	Kill() error
	Close() error
}
