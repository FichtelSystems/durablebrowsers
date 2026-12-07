package chrome

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a buffer two goroutines may use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRealStderr(t *testing.T) {
	if os.Getenv(EnvReal) == "" {
		t.Skip("set " + EnvReal + "=1 to start a real browser")
	}
	path, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	bare := exec.Command(path, "--headless=new", "--user-data-dir="+t.TempDir(), "--no-first-run", "--dump-dom", "about:blank")
	var bareErr bytes.Buffer
	bare.Stderr = &bareErr
	if err := bare.Run(); err != nil {
		t.Logf("the bare run: %v", err)
	}
	t.Logf("stderr without --enable-logging: %d bytes\n%s", bareErr.Len(), bareErr.String())

	var raw syncBuffer
	p, err := Launch(Options{UserDataDir: t.TempDir(), Stderr: &raw})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer p.Close(ctx)
	page := `data:text/html,<script>
console.error("first-secret\n[1:2:1206/101112.131415:ERROR:x.cc(1)] second-secret\nthird-secret");
console.error("data:text/plain,fourth-secret");
console.warn("https://shop.test/fifth-secret");
setTimeout(() => { throw new Error("sixth-secret") }, 0);
</script>`
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := p.Conn.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": page}, &target); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if err := p.Close(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the last lines through the pipe
	t.Logf("stderr with the daemon's flags: %d bytes\n%s", len(raw.String()), raw.String())
	tail := p.LogTail()
	t.Logf("the tail:\n%s", tail)
	for _, s := range []string{"first-secret", "second-secret", "third-secret", "fourth-secret", "fifth-secret", "sixth-secret", "shop.test"} {
		if strings.Contains(tail, s) {
			t.Errorf("the tail keeps %q", s)
		}
	}
}
