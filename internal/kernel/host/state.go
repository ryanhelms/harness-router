package host

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/ryanhelms/harness-router/internal/config"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
)

// stateKeyFile is the name of the store's AES key in its directory. Value
// files have 64-character hex names, so they never collide with it.
const stateKeyFile = "key"

// state is a plugin's encrypted key-value store in <Dir>/state. Each value
// is one file, sealed with AES-GCM under a 32-byte key kept beside the
// values. A state key never becomes a file name, because "." and ".." are
// valid keys: the file name is an HMAC-SHA256 of the key, and the key is
// the value's additional data, so a value moved to another key's file
// fails to open.
//
// The store creates nothing until its first Get, Put or Delete, because a
// plugin's Register may hold it but must do no I/O.
type state struct {
	dir string

	mu   sync.Mutex
	aead cipher.AEAD
	name []byte // HMAC key for file names
}

func newState(pluginDir string) *state {
	return &state{dir: filepath.Join(pluginDir, "state")}
}

var _ sdk.State = (*state)(nil)

// open creates the directory and key on first use.
func (s *state) open() (cipher.AEAD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aead != nil {
		return s.aead, nil
	}
	if err := config.EnsurePrivateDirectory(s.dir); err != nil {
		return nil, fmt.Errorf("host: state: %w", err)
	}
	key, err := stateKey(filepath.Join(s.dir, stateKeyFile))
	if err != nil {
		return nil, fmt.Errorf("host: state: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("harness-router state file names v1"))
	s.aead, s.name = aead, mac.Sum(nil)
	return aead, nil
}

// fileName returns the value file name of key. Call it after open.
func (s *state) fileName(key string) string {
	mac := hmac.New(sha256.New, s.name)
	mac.Write([]byte(key))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *state) prepare(ctx context.Context, key string) (cipher.AEAD, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if err := sdk.CheckStateKey(key); err != nil {
		return nil, "", err
	}
	aead, err := s.open()
	if err != nil {
		return nil, "", err
	}
	return aead, filepath.Join(s.dir, s.fileName(key)), nil
}

// Get returns the value of key. Data that fails to decrypt is an error,
// never a missing key.
func (s *state) Get(ctx context.Context, key string) ([]byte, bool, error) {
	aead, path, err := s.prepare(ctx, key)
	if err != nil {
		return nil, false, err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !fi.Mode().IsRegular() {
		return nil, false, errors.New("host: state: value is not a regular file")
	}
	sealed, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	n := aead.NonceSize()
	if len(sealed) < n {
		return nil, false, errors.New("host: state: value is corrupt")
	}
	value, err := aead.Open(nil, sealed[:n], sealed[n:], []byte(key))
	if err != nil {
		return nil, false, errors.New("host: state: value failed authentication")
	}
	if value == nil {
		value = []byte{}
	}
	return value, true, nil
}

// Put seals value and replaces key's file atomically.
func (s *state) Put(ctx context.Context, key string, value []byte) error {
	if err := sdk.CheckStateValue(value); err != nil {
		return err
	}
	aead, path, err := s.prepare(ctx, key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(value)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := aead.Seal(nonce, nonce, value, []byte(key))

	f, err := os.CreateTemp(s.dir, ".new-value-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(sealed)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Delete removes key. A missing key is not an error.
func (s *state) Delete(ctx context.Context, key string) error {
	_, path, err := s.prepare(ctx, key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// stateKey returns the 32-byte key at path, creating it on first use. It
// follows sessions.privateKey: a new key is published atomically, a
// concurrent first open never replaces an existing key, and a key file that
// is not a private regular file of 32 bytes is refused.
func stateKey(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		var key [32]byte
		if _, err = rand.Read(key[:]); err != nil {
			return nil, err
		}
		file, createErr := os.CreateTemp(filepath.Dir(path), ".new-state-key-*")
		if createErr != nil {
			return nil, createErr
		}
		defer os.Remove(file.Name())
		_, err = file.Write(key[:])
		if err == nil {
			err = file.Sync()
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		if linkErr := os.Link(file.Name(), path); linkErr != nil && !os.IsExist(linkErr) {
			return nil, linkErr
		}
		fi, err = os.Lstat(path)
	}
	if err != nil || !fi.Mode().IsRegular() || !config.PrivateRegularFile(path) {
		return nil, errors.New("invalid state key")
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid state key size")
	}
	return key, nil
}
