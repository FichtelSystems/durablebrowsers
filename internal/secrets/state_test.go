package secrets

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestStateFile(t *testing.T) {
	s, err := FileSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(`{"version":1,"cookies":[{"name":"sid","value":"secret-cookie-value"}]}`)
	data, err := SealState(s, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("DBLS\x01\x04file")) {
		t.Errorf("head: %q", data[:min(len(data), 10)])
	}
	if bytes.Contains(data, []byte("secret-cookie-value")) || bytes.Contains(data, []byte("sid")) {
		t.Error("the file holds the state in the clear")
	}
	got, err := OpenState(s, data)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("opened: %q %v", got, err)
	}
	other, err := FileSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenState(other, data); !errors.Is(err, ErrStateDamaged) {
		t.Errorf("another key: %v", err)
	}
	if _, err := OpenState(s, []byte("not a state")); !errors.Is(err, ErrStateDamaged) {
		t.Errorf("not a file: %v", err)
	}
	newer := bytes.Clone(data)
	newer[4] = 2
	if _, err := OpenState(s, newer); !errors.Is(err, ErrStateNewer) || !strings.Contains(err.Error(), "(2)") {
		t.Errorf("a newer layout: %v", err)
	}
	newer[4] = 0
	if _, err := OpenState(s, newer); !errors.Is(err, ErrStateDamaged) {
		t.Errorf("layout 0: %v", err)
	}
	if _, err := OpenState(s, data[:8]); !errors.Is(err, ErrStateDamaged) {
		t.Errorf("a file cut in its head: %v", err)
	}
	// A cut in the sealed bytes, behind a good head, is damage too (the seal cannot tell it from another key of the same kind).
	if _, err := OpenState(s, data[:len(data)-3]); !errors.Is(err, ErrStateDamaged) {
		t.Errorf("a cut file: %v", err)
	}
}
