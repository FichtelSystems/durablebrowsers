package chrome

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func processes() ([]proc, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []proc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		ppid, created, ok := stat(pid)
		if !ok {
			continue
		}
		if args := cmdline(pid); len(args) > 0 {
			out = append(out, proc{pid: pid, ppid: ppid, created: created, args: args})
		}
	}
	return out, nil
}

func cmdline(pid int) []string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(data) == 0 {
		return nil
	}
	parts := bytes.Split(bytes.TrimRight(data, "\x00"), []byte{0})
	if len(parts) == 1 && bytes.Contains(parts[0], []byte(" --")) {
		// Chrome set its title: one string of its arguments (retitled).
		return retitled(string(parts[0]))
	}
	var args []string
	for _, a := range parts {
		args = append(args, string(a))
	}
	return args
}

func stat(pid int) (ppid int, created int64, ok bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, 0, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0, 0, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	created, err2 := strconv.ParseInt(f[19], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return ppid, created, true
}

func end(pid int, created int64, match func(args []string) bool) error {
	if _, at, ok := stat(pid); !ok || at != created {
		return errGone
	}
	if !match(cmdline(pid)) {
		return errGone
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return errGone
		}
		return err
	}
	return nil
}
