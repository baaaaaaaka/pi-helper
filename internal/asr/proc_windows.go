//go:build windows

package asr

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// proc is a started child process inside a kill-on-close job object: killing
// the job (or the helper exiting) stops the child and all its children.
type proc struct {
	cmd *exec.Cmd
	job windows.Handle
}

func startProc(cmd *exec.Cmd, _ processLifetime) (*proc, error) {
	if cmd.Err == nil {
		path, err := windowsImagePath(cmd.Path)
		if err != nil {
			return nil, err
		}
		cmd.Path = path
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED
	cmd.WaitDelay = serverStopTimeout
	job, err := newKillOnCloseJob()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, windows.CloseHandle(job))
	}
	pid := uint32(cmd.Process.Pid)
	if err := enrollAndResume(job, pid); err != nil {
		killErr := cmd.Process.Kill()
		closeErr := windows.CloseHandle(job)
		return nil, errors.Join(err, killErr, closeErr, cmd.Wait())
	}
	return &proc{cmd: cmd, job: job}, nil
}

func enrollAndResume(job windows.Handle, pid uint32) (err error) {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(h)) }()
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		return fmt.Errorf("assign ASR subprocess to job: %w", err)
	}
	return resumePrimaryThread(pid)
}

func resumePrimaryThread(pid uint32) (err error) {
	// os/exec closes the primary thread handle. The suspended process has
	// not executed user code, so it cannot have started additional threads.
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(snapshot)) }()
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	err = windows.Thread32First(snapshot, &entry)
	const maxThreadsToCheck = 1 << 20
	for i := 0; i < maxThreadsToCheck && err == nil; i++ {
		if entry.OwnerProcessID == pid {
			return resumeThread(entry.ThreadID)
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		err = windows.Thread32Next(snapshot, &entry)
	}
	return fmt.Errorf("find suspended ASR primary thread: %w", errors.Join(err, errors.New("thread not found")))
}

func resumeThread(id uint32) (err error) {
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, id)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(thread)) }()
	_, err = windows.ResumeThread(thread)
	return err
}

// The Windows loader can reject an app-local DLL path even when the
// executable path itself fits MAX_PATH. Give it an extended image path
// while leaving argv unchanged.
func windowsImagePath(path string) (string, error) {
	path = filepath.FromSlash(path)
	if !strings.Contains(path, "\\") && filepath.VolumeName(path) == "" {
		return path, nil
	}
	if strings.HasPrefix(path, "\\\\?\\") || strings.HasPrefix(path, "\\\\.\\") || strings.HasPrefix(path, "\\??\\") {
		return path, nil
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(path, "\\\\") {
		return "\\\\?\\UNC\\" + path[2:], nil
	}
	return "\\\\?\\" + path, nil
}

func (p *proc) kill() {
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
	} else if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

// release closes the job handle after the process has exited.
func (p *proc) release() {
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}

// processID identifies a running process across PID reuse: its creation
// time and image path.
func processID(pid int) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	return handleID(h)
}

func handleID(h windows.Handle) (string, bool) {
	const stillActive = 259
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != stillActive {
		return "", false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return "", false
	}
	buf := make([]uint16, 4096)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return "", false
	}
	return fmt.Sprintf("%d %s", created.Nanoseconds(), windows.UTF16ToString(buf[:n])), true
}

// killIfMatches terminates pid if it is still the process identified by id;
// the check and the kill use one handle, so a recycled PID is never hit.
func killIfMatches(pid int, id string) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if got, ok := handleID(h); !ok || got != id {
		return nil
	}
	return windows.TerminateProcess(h, 1)
}

func newKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func freeBytes(path string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, nil, nil); err != nil {
		return 0, err
	}
	return free, nil
}
