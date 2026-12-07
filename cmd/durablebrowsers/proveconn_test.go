package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type forward struct {
	ln     net.Listener
	mu     sync.Mutex
	target string
	conns  []net.Conn
}

func newForward(t *testing.T, target string) *forward {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &forward{ln: ln, target: target}
	t.Cleanup(func() { ln.Close(); f.drop() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			target := f.target
			f.mu.Unlock()
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			f.mu.Lock()
			f.conns = append(f.conns, in, out)
			f.mu.Unlock()
			go func() { io.Copy(out, in); out.Close() }()
			go func() { io.Copy(in, out); in.Close() }()
		}
	}()
	return f
}

func (f *forward) takeOver(target string) {
	f.mu.Lock()
	f.target = target
	f.mu.Unlock()
	f.drop()
}

func (f *forward) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		c.Close()
	}
	f.conns = nil
}

// The next call opens a new connection, which must prove itself again: the impostor never sees the
// key, with a key proof (an SSH host) or an owner proof (--data).
func TestBridgeProvesEveryConnection(t *testing.T) {
	for _, withData := range []bool{false, true} {
		name := map[bool]string{false: "key proof", true: "owner proof"}[withData]
		t.Run(name, func(t *testing.T) {
			rec := &seen{}
			c, key := memDaemon(t, rec)
			good := strings.Repeat("ab", 32)
			var mu sync.Mutex
			var asked, auth []string
			impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				asked = append(asked, r.URL.Path)
				if a := r.Header.Get("Authorization"); a != "" {
					auth = append(auth, a)
				}
				mu.Unlock()
				if r.URL.Path == "/api/v1/health" {
					w.Write([]byte(`{"ok":true,"version":"test","proof":"` + good + `","keyProofs":["` + good + `","` + good + `"]}`))
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer impostor.Close()

			f := newForward(t, "127.0.0.1:"+strconv.Itoa(c.port))
			b := &bridge{common: common{data: t.TempDir(), port: 1}, url: "http://" + f.ln.Addr().String(), key: key,
				client: "worker-7", dir: t.TempDir(),
				startDaemon: func(common) error { t.Error("a daemon was started"); return nil }, waitFor: time.Second}
			if withData {
				b.proofData = c.data
			}
			cs := stdioClient(t, b)
			if res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_open", Arguments: map[string]any{}}); err != nil || res.IsError {
				t.Fatalf("through the daemon: %v %+v", err, res)
			}

			f.takeOver(strings.TrimPrefix(impostor.URL, "http://"))
			time.Sleep(300 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_open", Arguments: map[string]any{}})
			if err == nil && !res.IsError {
				t.Error("a call went through after the port was taken")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(asked) == 0 {
				t.Fatal("the impostor was never reached: the test proves nothing")
			}
			if len(auth) != 0 {
				t.Errorf("the impostor saw the key: %d times, on %v", len(auth), asked)
			}
			for _, p := range asked {
				if p != "/api/v1/health" {
					t.Errorf("the impostor was asked %s before it proved itself", p)
				}
			}
		})
	}
}

func TestProveRefusesAnAnswerSentAhead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 4096)
				c.Read(buf)
				body := `{"ok":true,"proof":"` + strings.Repeat("ab", 32) + `"}`
				answer := "HTTP/1.1 200 OK\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
				c.Write([]byte(answer + answer))
				time.Sleep(time.Second)
			}()
		}
	}()
	p := &prover{hostport: ln.Addr().String(), token: strings.Repeat("0", 64), noAnswer: "none", notOurs: "not ours"}
	if c, err := p.dial(context.Background()); err == nil {
		c.Close()
		t.Error("a connection with an answer sent ahead was taken")
	}
	if _, err := p.dialContext(context.Background(), "tcp", "127.0.0.1:1"); err == nil || !strings.Contains(err.Error(), "alone") {
		t.Errorf("another address: %v", err)
	}
}
