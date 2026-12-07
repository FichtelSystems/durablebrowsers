package secrets

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

const stateMagic = "DBLS"

const stateLayout = 1

// MaxStatePlain is the most a state may hold unsealed and unpacked.
const MaxStatePlain = 64 << 20

// stateBind is what every light file is sealed for.
var stateBind = []byte("durablebrowsers light profile state\x00v1")

// ErrStateOpen is a light file sealed by another kind of sealer than this daemon's (DPAPI and the file key).
var ErrStateOpen = errors.New("the profile's saved logins could not be unsealed: they were sealed by another kind of key (another system or user setup)")

var ErrStateDamaged = errors.New("the profile's saved logins could not be opened: the file is damaged (cut short, changed, or not one the daemon wrote), or was sealed with another key")

var ErrStateNewer = errors.New("a newer daemon wrote it")

func SealState(s Sealer, plain []byte) ([]byte, error) {
	if len(plain) > MaxStatePlain {
		return nil, fmt.Errorf("the profile's state is over %d MB", MaxStatePlain>>20)
	}
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	if _, err := zw.Write(plain); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	sealed, err := s.Seal(packed.Bytes(), stateBind)
	if err != nil {
		return nil, fmt.Errorf("the profile's state could not be sealed: %w", err)
	}
	name := s.Name()
	out := make([]byte, 0, len(stateMagic)+2+len(name)+len(sealed))
	out = append(out, stateMagic...)
	out = append(out, stateLayout, byte(len(name)))
	out = append(out, name...)
	return append(out, sealed...), nil
}

// A file sealed by another sealer than s, or one that does not open, is ErrStateOpen.
func OpenState(s Sealer, data []byte) ([]byte, error) {
	head := len(stateMagic) + 2
	if len(data) < head || string(data[:len(stateMagic)]) != stateMagic {
		return nil, ErrStateDamaged
	}
	switch layout := data[len(stateMagic)]; {
	case layout > stateLayout:
		return nil, fmt.Errorf("the profile's saved logins are of a newer layout (%d): update the daemon: %w", layout, ErrStateNewer)
	case layout != stateLayout:
		return nil, ErrStateDamaged
	}
	n := int(data[len(stateMagic)+1])
	if n == 0 || len(data) <= head+n {
		return nil, ErrStateDamaged
	}
	if string(data[head:head+n]) != s.Name() {
		return nil, ErrStateOpen
	}
	packed, err := s.Open(data[head+n:], stateBind)
	if err != nil {
		return nil, ErrStateDamaged // the head is good: the payload is damaged, or of another key
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, ErrStateDamaged
	}
	plain, err := io.ReadAll(io.LimitReader(zr, MaxStatePlain+1))
	if err != nil || len(plain) > MaxStatePlain {
		return nil, ErrStateDamaged
	}
	return plain, nil
}
