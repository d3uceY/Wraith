//go:build windows

package terminal

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winProcess struct {
	pid       int
	job       windows.Handle
	jobErr    error
	closeOnce sync.Once
}

func configureProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

func attachProcess(cmd *exec.Cmd) (process, error) {
	p := &winProcess{pid: cmd.Process.Pid}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		p.jobErr = err
		return p, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		windows.CloseHandle(job)
		p.jobErr = err
		return p, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		p.jobErr = err
		return p, err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		p.jobErr = err
		return p, err
	}
	p.job = job
	return p, nil
}

func (p *winProcess) Graceful() error {
	if p.job == 0 {
		return p.taskkill()
	}
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.pid)); err == nil {
		return nil
	}
	// A process without a shared console cannot receive Ctrl+Break. The job
	// object is the closest portable equivalent to "stop now".
	return windows.TerminateJobObject(p.job, 1)
}

func (p *winProcess) Interrupt() error {
	if p.job == 0 {
		return p.Kill()
	}
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.pid)); err == nil {
		return nil
	}
	return p.Terminate()
}

func (p *winProcess) Terminate() error {
	if p.job != 0 {
		return windows.TerminateJobObject(p.job, 1)
	}
	return p.taskkill()
}

func (p *winProcess) Kill() error {
	if p.job != 0 {
		return windows.TerminateJobObject(p.job, 1)
	}
	return p.taskkill()
}

func (p *winProcess) taskkill() error {
	if p.pid <= 0 {
		return nil
	}
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(p.pid))
	_ = cmd.Run()
	return nil
}

func (p *winProcess) Close() error {
	if p.job == 0 {
		return nil
	}
	p.closeOnce.Do(func() {
		_ = windows.CloseHandle(p.job)
	})
	return nil
}
