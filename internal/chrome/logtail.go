package chrome

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	tailLines = 12
	tailLine  = 240
)

type logTail struct {
	pid   int // the browser process's; 0 keeps the lines of any process (tests)
	mu    sync.Mutex
	lines []string
}

func (t *logTail) read(r io.Reader, also io.Writer) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 0, 4096), 1<<20)
	for s.Scan() {
		line := s.Text()
		if also != nil {
			_, _ = io.WriteString(also, line+"\n")
		}
		t.add(line)
	}
	_, _ = io.Copy(io.Discard, r)
}

func (t *logTail) add(line string) {
	line = clean(line, t.pid)
	if line == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > tailLines {
		t.lines = append(t.lines[:0], t.lines[len(t.lines)-tailLines:]...)
	}
}

func (t *logTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}

// logPrefix is the start of a line of Chrome's log, at a level worth keeping.
var logPrefix = regexp.MustCompile(`^\[(\d+):\d+:\d{4}/\d{6}\.\d+:(WARNING|ERROR|FATAL):([\w.\-/\\]+)(\(\d+\)|:\d+)\] `)

var address = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.\-]*):(\S+)`)

var (
	hostish = regexp.MustCompile(`\b(?:[A-Za-z0-9\-]+\.)+[A-Za-z][A-Za-z0-9\-]*\b`)
	ipish   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
)

// secretish is a name that says its value is a secret, and that value.
var secretish = regexp.MustCompile(`(?i)\b(token|secret|password|passwd|auth[a-z]*|cookie|session[a-z_]*|api[_-]?key|key)(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`)

func own(host string) bool {
	h := strings.ToLower(host)
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.HasSuffix(h, "]") {
		h = h[:i]
	}
	return h == "127.0.0.1" || h == "localhost" || h == "[::1]"
}

func cutAddress(m string) string {
	scheme, rest, _ := strings.Cut(m, ":")
	switch strings.ToLower(scheme) {
	case "http", "https", "ws", "wss":
		if host, ok := strings.CutPrefix(rest, "//"); ok {
			host, _, _ = strings.Cut(host, "/")
			if own(host) {
				return scheme + "://" + host + "/…"
			}
			return scheme + "://…"
		}
	}
	return scheme + ":…"
}

func clean(line string, pid int) string {
	line = strings.TrimRight(line, "\r ")
	m := logPrefix.FindStringSubmatchIndex(line)
	if m == nil {
		return ""
	}
	if pid != 0 && line[m[2]:m[3]] != strconv.Itoa(pid) {
		return ""
	}
	if strings.Contains(line[m[6]:m[7]], "CONSOLE") || strings.Contains(line, "CONSOLE(") {
		return ""
	}
	prefix, msg := line[:m[1]], line[m[1]:]
	msg = address.ReplaceAllStringFunc(msg, cutAddress)
	msg = hostish.ReplaceAllStringFunc(msg, func(h string) string {
		if own(h) {
			return h
		}
		return "…"
	})
	msg = ipish.ReplaceAllStringFunc(msg, func(ip string) string {
		if ip == "127.0.0.1" {
			return ip
		}
		return "…"
	})
	msg = secretish.ReplaceAllString(msg, "$1$2…")
	line = prefix + msg
	if len(line) > tailLine {
		cut := tailLine
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = line[:cut] + "…"
	}
	return line
}
