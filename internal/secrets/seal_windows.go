package secrets

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI for this Windows user.
func NewSealer(dataDir string) (Sealer, error) { return dpapi{}, nil }

// dpapi seals with CryptProtectData for the user the daemon runs as.
type dpapi struct{}

func (dpapi) Name() string { return "dpapi" }

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

// take copies what DPAPI wrote and frees its buffer, after overwriting it.
func take(out *windows.DataBlob) []byte {
	if out.Data == nil {
		return nil
	}
	buf := unsafe.Slice(out.Data, out.Size)
	data := append([]byte(nil), buf...)
	clear(buf)
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return data
}

func (dpapi) Seal(plain, bind []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(plain), nil, blob(bind), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(&out), nil
}

func (dpapi) Open(sealed, bind []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(sealed), nil, blob(bind), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errOpen
	}
	return take(&out), nil
}
