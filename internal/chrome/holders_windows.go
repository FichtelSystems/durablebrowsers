package chrome

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func processes() ([]proc, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var out []proc
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		pid := e.ProcessID
		if pid == 0 {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			continue
		}
		line, lerr := commandLine(h)
		created, cerr := createdAt(h)
		windows.CloseHandle(h)
		if lerr != nil || cerr != nil || line == "" {
			continue
		}
		out = append(out, proc{pid: int(pid), ppid: int(e.ParentProcessID), created: created, args: splitCommandLine(line)})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return out, nil
}

func createdAt(h windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return int64(created.HighDateTime)<<32 | int64(created.LowDateTime), nil
}

func end(pid int, created int64, match func(args []string) bool) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return errGone // no process has that id any more
		}
		return err
	}
	defer windows.CloseHandle(h)
	if at, err := createdAt(h); err != nil || at != created {
		return errGone // another process got the id
	}
	line, err := commandLine(h)
	if err != nil {
		return errGone // it ended meanwhile
	}
	if !match(splitCommandLine(line)) {
		return errGone
	}
	return windows.TerminateProcess(h, 1)
}

func commandLine(h windows.Handle) (string, error) {
	var need uint32
	err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &need)
	if err != nil && !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && !errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) && !errors.Is(err, windows.STATUS_BUFFER_OVERFLOW) {
		return "", err
	}
	if need < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
		return "", nil
	}
	buf := make([]uint64, (need+7)/8)
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)*8), &need); err != nil {
		return "", err
	}
	us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	if us.Length == 0 || us.Buffer == nil {
		return "", nil
	}
	return us.String(), nil
}

func splitCommandLine(line string) []string {
	p, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil
	}
	var argc int32
	argv, err := windows.CommandLineToArgv(p, &argc)
	if err != nil {
		return nil
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(argv)))
	args := make([]string, 0, argc)
	for _, a := range argv[:argc:argc] {
		args = append(args, windows.UTF16PtrToString(&a[0]))
	}
	return args
}
