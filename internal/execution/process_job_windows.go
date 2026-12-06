//go:build windows

package execution

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const stillActiveExitCode = uint32(259)

type WindowsJobOptions struct {
	KillOnJobClose bool
}

type WindowsProcessJob struct {
	mu            sync.Mutex
	cmd           *exec.Cmd
	job           windows.Handle
	processHandle windows.Handle
	terminated    bool
	closed        bool
}

func PrepareWindowsSuspendedProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
}

func NewWindowsProcessJob(cmd *exec.Cmd) *WindowsProcessJob {
	return &WindowsProcessJob{cmd: cmd}
}

func StartWindowsProcessJob(cmd *exec.Cmd, opts WindowsJobOptions) (*WindowsProcessJob, error) {
	PrepareWindowsSuspendedProcess(cmd)
	proc := NewWindowsProcessJob(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc.Attach(opts)
	return proc, nil
}

func (p *WindowsProcessJob) Attach(opts WindowsJobOptions) {
	p.attach(opts, createWindowsJobObject)
}

func (p *WindowsProcessJob) attach(opts WindowsJobOptions, createJob func(WindowsJobOptions) (windows.Handle, error)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed || p.terminated || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	pid := p.cmd.Process.Pid

	defer func() {
		if !ResumeProcessThreads(pid) {
			_ = p.terminateLocked()
		}
	}()

	handle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		uint32(pid),
	)
	if err != nil {
		return
	}
	p.processHandle = handle

	job, err := createJob(opts)
	if err != nil {
		return
	}
	if err := windows.AssignProcessToJobObject(job, handle); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	p.job = job
}

func createWindowsJobObject(opts WindowsJobOptions) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	if opts.KillOnJobClose {
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); err != nil {
			_ = windows.CloseHandle(job)
			return 0, err
		}
	}
	return job, nil
}

func ResumeProcessThreads(pid int) bool {
	if pid <= 0 {
		return false
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()

	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	resumed := false
	for err := windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != uint32(pid) {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			continue
		}
		if _, err := windows.ResumeThread(thread); err == nil {
			resumed = true
		}
		_ = windows.CloseHandle(thread)
	}
	return resumed
}

func (p *WindowsProcessJob) Terminate() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.terminateLocked()
}

func (p *WindowsProcessJob) terminateLocked() error {
	if p.closed || p.terminated {
		return nil
	}
	p.terminated = true
	if p.job != 0 {
		return windows.TerminateJobObject(p.job, 1)
	}
	if p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	if p.processHandle == 0 {
		err := p.cmd.Process.Kill()
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(p.processHandle, &exitCode); err == nil {
		if exitCode != stillActiveExitCode {
			return nil
		}
		taskkill := taskkillPath()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		treeErr := exec.CommandContext(ctx, taskkill, "/T", "/F", "/PID", strconv.Itoa(p.cmd.Process.Pid)).Run()
		cancel()
		var afterCode uint32
		if err := windows.GetExitCodeProcess(p.processHandle, &afterCode); err == nil && afterCode != stillActiveExitCode {
			return nil
		}
		termErr := windows.TerminateProcess(p.processHandle, 1)
		if errors.Is(termErr, windows.ERROR_ACCESS_DENIED) {
			if err := windows.GetExitCodeProcess(p.processHandle, &afterCode); err == nil && afterCode != stillActiveExitCode {
				return nil
			}
		}
		return errors.Join(treeErr, termErr)
	}
	return windows.TerminateProcess(p.processHandle, 1)
}

func (p *WindowsProcessJob) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
	if p.processHandle != 0 {
		_ = windows.CloseHandle(p.processHandle)
		p.processHandle = 0
	}
}

func (p *WindowsProcessJob) JobHandle() windows.Handle {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.job
}

func (p *WindowsProcessJob) ProcessHandle() windows.Handle {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.processHandle
}
