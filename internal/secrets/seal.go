package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Sealer seals a secret's bytes so that only this user on this machine opens them.
type Sealer interface {
	// Name is what the store keeps of how a secret was sealed.
	Name() string
	Seal(plain, bind []byte) ([]byte, error)
	Open(sealed, bind []byte) ([]byte, error)
}

// KeyFile is the file key's name in the data folder, on a system without DPAPI.
const KeyFile = "secrets.key"

// errOpen is every failure to open sealed bytes, in words of the daemon's own.
var errOpen = errors.New("the secret could not be unsealed: it was sealed by another user, on another machine or with another key; set it again")

type fileSealer struct{ key []byte }

// On a Unix system a key file that others may read is refused.
func FileSealer(dataDir string) (Sealer, error) {
	path := filepath.Join(dataDir, KeyFile)
	key, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := makeKey(path); err != nil {
			return nil, err
		}
		key, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("the key of the secrets could not be read: %w", err)
	}
	for i := 0; i < 5 && len(key) < 32; i++ {
		time.Sleep(20 * time.Millisecond)
		if key, err = os.ReadFile(path); err != nil {
			return nil, fmt.Errorf("the key of the secrets could not be read: %w", err)
		}
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("the key of the secrets (%s) is not 32 bytes: move it away to start with no secrets", KeyFile)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("the key of the secrets (%s) could not be checked: %w", KeyFile, err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("the key of the secrets (%s) may be read by other users: chmod 600 it", KeyFile)
		}
	}
	return &fileSealer{key: key}, nil
}

func makeKey(path string) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), KeyFile+".*")
	if err != nil {
		return fmt.Errorf("the key of the secrets could not be made: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		f.Close()
		return fmt.Errorf("the key of the secrets could not be made private: %w", err)
	}
	_, werr := f.Write(key)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("the key of the secrets could not be written: %w", werr)
	}
	err = os.Link(tmp, path)
	switch {
	case err == nil, errors.Is(err, fs.ErrExist):
		return nil
	}
	f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the key of the secrets could not be put in place: %w", err)
	}
	_, werr = f.Write(key)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("the key of the secrets could not be written: %w", werr)
	}
	return nil
}

func (s *fileSealer) Name() string { return "file" }

func (s *fileSealer) aead() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *fileSealer) Seal(plain, bind []byte) ([]byte, error) {
	g, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, plain, bind), nil
}

func (s *fileSealer) Open(sealed, bind []byte) ([]byte, error) {
	g, err := s.aead()
	if err != nil {
		return nil, err
	}
	if len(sealed) < g.NonceSize() {
		return nil, errOpen
	}
	plain, err := g.Open(nil, sealed[:g.NonceSize()], sealed[g.NonceSize():], bind)
	if err != nil {
		return nil, errOpen
	}
	return plain, nil
}
