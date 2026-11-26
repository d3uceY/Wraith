//go:build !windows

package terminal

import (
	"errors"
	"os/exec"
	"syscall"
)

type unixProcess struct {
	pid int
}

func configureProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attachProcess(cmd *exec.Cmd) (process, error) {
	return &unixProcess{pid: cmd.Process.Pid}, nil
}

func (p *unixProcess) signal(sig syscall.Signal) error {
	if p.pid <= 0 {
		return nil
	}
	err := syscall.Kill(-p.pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (p *unixProcess) Graceful() error  { return p.signal(syscall.SIGTERM) }
func (p *unixProcess) Interrupt() error { return p.signal(syscall.SIGINT) }
func (p *unixProcess) Terminate() error { return p.signal(syscall.SIGTERM) }
func (p *unixProcess) Kill() error      { return p.signal(syscall.SIGKILL) }
func (p *unixProcess) Close() error     { return nil }
