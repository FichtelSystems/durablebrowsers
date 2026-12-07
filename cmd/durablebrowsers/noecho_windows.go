package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func readNoEcho(f *os.File, prompt string) (line string, isTerm bool, err error) {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		if minttyPty(h) {
			return "", true, errors.New("this terminal (mintty) would show the secret as it is typed: pipe the value from a file, or run the command in Windows Terminal")
		}
		return "", false, nil
	}
	fmt.Fprint(os.Stderr, prompt)
	if err := windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT); err != nil {
		return "", true, fmt.Errorf("the console's echo could not be turned off: %w", err)
	}
	restore := func() {
		_ = windows.SetConsoleMode(h, mode)
		fmt.Fprintln(os.Stderr)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	done := make(chan struct{})
	go func() {
		select {
		case <-sig:
			restore()
			os.Exit(130)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(sig)
		close(done)
		restore()
	}()
	s, rerr := bufio.NewReader(f).ReadString('\n')
	if rerr != nil && s == "" {
		return "", true, fmt.Errorf("the secret could not be read: %w", rerr)
	}
	return strings.TrimRight(s, "\r\n"), true, nil
}

func minttyPty(h windows.Handle) bool {
	if t, err := windows.GetFileType(h); err != nil || t != windows.FILE_TYPE_PIPE {
		return false
	}
	name := pipeName(h)
	return (strings.Contains(name, "msys-") || strings.Contains(name, "cygwin-")) && strings.Contains(name, "-pty")
}

func pipeName(h windows.Handle) string {
	buf := make([]byte, 4+2*512)
	if windows.GetFileInformationByHandleEx(h, windows.FileNameInfo, &buf[0], uint32(len(buf))) != nil {
		return ""
	}
	n := int(binary.LittleEndian.Uint32(buf[:4])) / 2
	if n > 512 {
		n = 512
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(buf[4+2*i:])
	}
	return string(utf16.Decode(u))
}
