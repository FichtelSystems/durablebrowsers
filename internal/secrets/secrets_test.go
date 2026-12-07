package secrets

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestCodeRFC6238(t *testing.T) {
	seed := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		if got := totpCode(seed, time.Unix(unix, 0)); got != want {
			t.Errorf("at %d: %s, want %s", unix, got, want)
		}
	}
	if l := left(time.Unix(59, 0)); l != time.Second {
		t.Errorf("left at 59 s: %v", l)
	}
}

func TestParseSeed(t *testing.T) {
	want := []byte("12345678901234567890")
	b32 := base32.StdEncoding.EncodeToString(want) // GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ
	for _, in := range []string{
		b32, strings.ToLower(b32), "gezd gnbv gy3t qojq gezd gnbv gy3t qojq",
		"otpauth://totp/Shop:me?secret=" + b32 + "&issuer=Shop&algorithm=SHA1&digits=6&period=30",
	} {
		got, err := parseSeed(in)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%q: %x %v", in, got, err)
		}
	}
	for _, in := range []string{"", "not base32!", "GEZDGNBV", "otpauth://hotp/x?secret=" + b32, "otpauth://totp/x?secret=" + b32 + "&digits=8", "otpauth://totp/x?secret=" + b32 + "&algorithm=SHA256"} {
		_, err := parseSeed(in)
		if err == nil {
			t.Errorf("%q was taken", in)
		} else if in != "" && strings.Contains(err.Error(), in) {
			t.Errorf("the error repeats the seed: %v", err)
		}
	}
}

// On Unix a key file others may read is refused.
func TestFileSealer(t *testing.T) {
	dir := t.TempDir()
	s, err := FileSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal([]byte("hunter2-value"), bind("x_a"))
	if err != nil || bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatalf("seal: %x %v", sealed, err)
	}
	again, _ := FileSealer(dir)
	if plain, err := again.Open(sealed, bind("x_a")); err != nil || string(plain) != "hunter2-value" {
		t.Errorf("open with the same key: %q %v", plain, err)
	}
	if _, err := again.Open(sealed, bind("x_b")); err == nil {
		t.Error("opened as another row")
	}
	other, _ := FileSealer(t.TempDir())
	if _, err := other.Open(sealed, bind("x_a")); err == nil {
		t.Error("opened under another key")
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(filepath.Join(dir, KeyFile))
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("key file mode %v", fi.Mode().Perm())
		}
		_ = os.Chmod(filepath.Join(dir, KeyFile), 0o644)
		if _, err := FileSealer(dir); err == nil {
			t.Error("a key file others may read was taken")
		}
	}
}

// This system's sealer (DPAPI on Windows) opens what it sealed, for that row only.
func TestSystemSealer(t *testing.T) {
	s, err := NewSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal([]byte("hunter2-value"), bind("x_a"))
	if err != nil || bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatalf("seal: %v", err)
	}
	if plain, err := s.Open(sealed, bind("x_a")); err != nil || string(plain) != "hunter2-value" {
		t.Errorf("open: %v", err)
	}
	if _, err := s.Open(sealed, bind("x_b")); err == nil {
		t.Error("opened as another row")
	}
	if runtime.GOOS == "windows" && s.Name() != "dpapi" {
		t.Errorf("windows seals with %s", s.Name())
	}
}

func openBox(t *testing.T) (*Box, *store.Store, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, _ := st.CreateWorkspace("w", "")
	s, err := NewSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return New(st, s), st, ws.ID
}

func ptr[T any](v T) *T { return &v }

// The box keeps a value and a seed sealed, lists names, sites and use, and changes a part without losing the other.
func TestBox(t *testing.T) {
	b, st, ws := openBox(t)
	const value = "correct-horse-battery"
	if _, _, err := b.Set(ws, "shop", Change{Value: ptr(value)}); err == nil {
		t.Error("a new secret without sites was taken")
	}
	inf, created, err := b.Set(ws, "shop", Change{Sites: &[]string{"Shop.example", "shop.example", "*.shop.example"}, Value: ptr(value)})
	if err != nil || !created || len(inf.Sites) != 2 || !inf.HasValue || inf.HasCode {
		t.Fatalf("set: %+v %v %v", inf, created, err)
	}
	row, _ := st.Secret(ws, "shop")
	if bytes.Contains(row.Sealed, []byte(value)) || row.Seal != b.Sealing() {
		t.Error("the store holds the plain value")
	}
	seed := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	inf, created, err = b.Set(ws, "shop", Change{Seed: ptr(seed)})
	if err != nil || created || !inf.HasValue || !inf.HasCode || len(inf.Sites) != 2 {
		t.Fatalf("add a seed: %+v %v %v", inf, created, err)
	}
	ctx := context.Background()
	if got, row, err := b.Text(ctx, ws, "shop", false); err != nil || got != value || row.Kind != KindPassword || len(row.Sites) != 2 {
		t.Errorf("value: %v", err)
	}
	b.Now = func() time.Time { return time.Unix(1111111085, 0) } // 25 s left
	if got, _, err := b.Text(ctx, ws, "shop", true); err != nil || got != "081804" {
		t.Errorf("code: %q %v", got, err)
	}
	var slept time.Duration
	b.sleep = func(_ context.Context, d time.Duration) error { slept = d; return nil }
	b.Now = func() time.Time { return time.Unix(1111111108, 0).Add(500 * time.Millisecond) }
	if got, _, _ := b.Text(ctx, ws, "shop", true); got != totpCode([]byte("12345678901234567890"), time.Unix(1111111110, 0)) || slept != 1500*time.Millisecond {
		t.Errorf("the code at the end of its step: %q after %v", got, slept)
	}
	if list, _ := b.List(ws); list[0].Uses != 0 {
		t.Errorf("an unsealing counted as a fill: %+v", list)
	}
	b.Used(ws, "shop")
	list, _ := b.List(ws)
	if len(list) != 1 || list[0].Uses != 1 || list[0].UsedAt == 0 {
		t.Errorf("list: %+v", list)
	}
	if inf, _, err := b.Set(ws, "shop", Change{Value: ptr("")}); err != nil || inf.HasValue || !inf.HasCode {
		t.Errorf("value away: %+v %v", inf, err)
	}
	if _, _, err := b.Text(ctx, ws, "shop", false); !errors.Is(err, ErrNoValue) {
		t.Errorf("no value: %v", err)
	}
	if _, _, err := b.Set(ws, "shop", Change{Seed: ptr("")}); err == nil {
		t.Error("a secret with nothing in it was kept")
	}
	for _, c := range []Change{
		{Sites: &[]string{"https://shop.example/login"}, Value: ptr("x")},
		{Sites: &[]string{"shop.example"}, Value: ptr("line\nbreak")},
		{Sites: &[]string{"shop.example"}, Seed: ptr("short")},
	} {
		_, _, err := b.Set(ws, "other", c)
		var inv *Invalid
		if !errors.As(err, &inv) {
			t.Errorf("%+v: %v", c, err)
		} else if strings.Contains(err.Error(), "zzqq") || strings.Contains(err.Error(), "short") {
			t.Errorf("the error repeats the value: %v", err)
		}
	}
	if _, _, err := b.Set(ws, "bad name", Change{Sites: &[]string{"a.example"}, Value: ptr("x")}); err == nil {
		t.Error("a name with a space was taken")
	}
	if err := b.Delete(ws, "shop"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Text(ctx, ws, "shop", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

func TestRefused(t *testing.T) {
	sites := []string{"shop.example", "*.bank.example", "127.0.0.1", "localhost:5173"}
	for addr, ok := range map[string]bool{
		"https://shop.example/login":          true,
		"https://SHOP.example./login":         true,
		"https://user:pw@shop.example/":       true,
		"https://evil.example/?shop.example":  false,
		"https://shop.example.evil.example/":  false,
		"https://shop.example@evil.example/":  false,
		"http://shop.example/login":           false,
		"https://www.bank.example/":           true,
		"https://bank.example/":               false,
		"http://127.0.0.1:8080/login":         true,
		"http://localhost:5173/":              true,
		"http://localhost:5174/":              false,
		"https://shop.example:8443/":          true,
		"null":                                false,
		"":                                    false,
		"data:text/html,<input>":              false,
		"file:///C:/login.html":               false,
		"https://xn--shp-sna.example/":        false,
		"https://127.0.0.1.nip.io/":           false,
		"https://[::1]/":                      false,
		"http://[::1]:80/":                    false,
		"javascript:alert(1)//shop.example":   false,
		"https://shop.example:443/x?y#z":      true,
		"https://shop.example\\@evil.example": false,
	} {
		if got := Refused(sites, addr) == ""; got != ok {
			t.Errorf("%q: allowed %v, want %v (%s)", addr, got, ok, Refused(sites, addr))
		}
	}
	if why := Refused(sites, "https://evil.example/secret-path"); strings.Contains(why, "evil") || strings.Contains(why, "secret-path") {
		t.Errorf("the reason repeats the address: %s", why)
	}
}
