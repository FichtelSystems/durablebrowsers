package chrome

import (
	"os"
	"slices"
	"testing"
)

// A command line is split as Chrome splits its own.
func TestSplitCommandLine(t *testing.T) {
	line := `"C:\Program Files\Google\Chrome\Application\chrome.exe" "--user-data-dir=C:\Users\a b\data\profiles\p_1" --remote-debugging-pipe about:blank`
	want := []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `--user-data-dir=C:\Users\a b\data\profiles\p_1`, "--remote-debugging-pipe", "about:blank"}
	if got := splitCommandLine(line); !slices.Equal(got, want) {
		t.Errorf("split: %q", got)
	}
	if dir, ok := holds(splitCommandLine(line), `C:\Users\a b\data`, `C:\Users\a b\data\profiles\p_1`); !ok || dir != `C:\Users\a b\data\profiles\p_1` {
		t.Errorf("holds: %q %v", dir, ok)
	}
}

func TestProcessesReadCommandLines(t *testing.T) {
	ps, err := processes()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) < 2 {
		t.Fatalf("%d processes", len(ps))
	}
	found := false
	for _, p := range ps {
		if p.pid == os.Getpid() && len(p.args) > 0 {
			found = true
		}
	}
	if !found {
		t.Error("this process is not among them")
	}
}
