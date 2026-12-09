package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const envBenchSessions = "DURABLEBROWSERS_BENCH_SESSIONS"

func TestRealBench(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	sessions := budgetHeldFor
	if v := os.Getenv(envBenchSessions); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("%s=%q: not a number of sessions", envBenchSessions, v)
		}
		sessions = n
	}
	m, err := runBench(context.Background(), benchOptions{
		Sessions: sessions,
		Spawn: func(data string, extra []string) *exec.Cmd {
			args := append([]string{"--data", data, "--port", "0"}, extra...)
			if bin := os.Getenv(envBin); bin != "" {
				return exec.Command(bin, append([]string{"serve"}, args...)...)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRealHelperServe$")
			cmd.Env = append(os.Environ(), envServe+"="+strings.Join(args, "\x1f"))
			return cmd
		},
		Log: testLog{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := benchRows(m)
	var table bytes.Buffer
	renderBench(&table, rows)
	t.Logf("the budgets of docs/budgets.md, %d sessions:\n%s", sessions, table.String())
	failures, known := holdRows(rows, benchGapsOn(runtime.GOOS))
	for _, k := range known {
		t.Log(k)
	}
	for _, f := range failures {
		t.Error(f)
	}
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}
