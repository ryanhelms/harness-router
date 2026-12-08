package config

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// This namespace cannot be confused with a CLI environment variable name.
const decisionSecretNamespace = "router-secret:"
const decisionSecretPrefix = decisionSecretNamespace + "v1:"
const maxDecisionKeyBytes = 4096

var errDecisionCredential = errors.New("decision credential unavailable for this model")

type decisionSecretRecord struct {
	Version int    `json:"version"`
	URL     string `json:"url"`
	Model   string `json:"model"`
	Key     string `json:"key"`
}

// DecisionSecret holds a single proposed credential in memory until its
// endpoint has passed verification. No plaintext is placed in the Model.
type DecisionSecret struct {
	home  string
	model Model
	key   string
}

func (*DecisionSecret) String() string   { return "[decision credential]" }
func (*DecisionSecret) GoString() string { return "[decision credential]" }

func IsDecisionSecret(ref string) bool {
	id, ok := strings.CutPrefix(ref, decisionSecretPrefix)
	if !ok || len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func validDecisionKey(key string) bool {
	if len(key) == 0 || len(key) > maxDecisionKeyBytes {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

func validDecisionSecretModel(m Model) bool {
	u, err := url.Parse(m.URL)
	return m.DecisionOnly() && !m.Local && m.Model != "" && len(m.Model) <= 256 && len(m.URL) <= 4096 && err == nil && u.Hostname() != "" &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		(u.Scheme == "https" || u.Scheme == "http" && IsLoopback(m.URL))
}

// NewDecisionSecret stages a fresh, unguessable reference even for a rotation
// of the same key. Unrelated router homes, endpoints and model IDs cannot use it.
func NewDecisionSecret(home string, m Model, key string) (*DecisionSecret, error) {
	if home == "" || !validDecisionSecretModel(m) || !validDecisionKey(key) {
		return nil, errors.New("an API key must be a nonempty printable token for a hosted System One model")
	}
	absolute, err := filepath.Abs(home)
	if err != nil {
		return nil, errDecisionCredential
	}
	var id [32]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, errDecisionCredential
	}
	m.KeyEnv = decisionSecretPrefix + hex.EncodeToString(id[:])
	return &DecisionSecret{home: absolute, model: m, key: key}, nil
}

func (s *DecisionSecret) Model() Model { return s.model }

type decisionSecretContextKey string

// WithContext enables only the verification requests for this exact staged
// reference. Wrapping the same context can stage several distinct models.
func (s *DecisionSecret) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, decisionSecretContextKey(s.model.KeyEnv), s)
}

func credentialDirectory(home string, create bool) (string, error) {
	if home == "" {
		return "", errDecisionCredential
	}
	dir := filepath.Join(home, "decision-credentials")
	if create {
		if err := createDecisionDirectory(dir); err != nil {
			return "", errDecisionCredential
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privateDecisionPath(dir, info) {
		return "", errDecisionCredential
	}
	return dir, nil
}

func readDecisionKey(home string, m Model) (string, error) {
	dir, err := credentialDirectory(home, false)
	if err != nil {
		return "", err
	}
	name := filepath.Join(dir, strings.TrimPrefix(m.KeyEnv, decisionSecretPrefix)+".json")
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !privateDecisionPath(name, info) {
		return "", errDecisionCredential
	}
	file, err := os.Open(name)
	if err != nil {
		return "", errDecisionCredential
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || !privateDecisionPath(name, opened) {
		return "", errDecisionCredential
	}
	const maxRecordBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(file, maxRecordBytes+1))
	if err != nil || len(raw) > maxRecordBytes {
		return "", errDecisionCredential
	}
	var record decisionSecretRecord
	if json.Unmarshal(raw, &record) != nil || record.Version != 1 || record.URL != m.URL || record.Model != m.Model || !validDecisionKey(record.Key) {
		return "", errDecisionCredential
	}
	return record.Key, nil
}

// ModelCredential resolves credentials only for an already-selected model.
// Existing operator-authored key_env settings keep their environment semantics.
func ModelCredential(ctx context.Context, home string, m Model) (string, error) {
	if m.KeyEnv == "" {
		return "", nil
	}
	if !strings.HasPrefix(m.KeyEnv, decisionSecretNamespace) {
		key := os.Getenv(m.KeyEnv)
		if strings.TrimSpace(key) == "" {
			return "", errors.New("configured model credential is unavailable")
		}
		return key, nil
	}
	if !IsDecisionSecret(m.KeyEnv) || !validDecisionSecretModel(m) || home == "" {
		return "", errDecisionCredential
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", errDecisionCredential
	}
	if staged, ok := ctx.Value(decisionSecretContextKey(m.KeyEnv)).(*DecisionSecret); ok {
		if staged.home != abs || staged.model.URL != m.URL || staged.model.Model != m.Model {
			return "", errDecisionCredential
		}
		return staged.key, nil
	}
	return readDecisionKey(abs, m)
}

// Persist publishes the verified key under an immutable name. A new binding
// is activated only by the separate config publish. Older readers retain their
// original key, including a request concurrently using the previous config.
func (s *DecisionSecret) Persist() error {
	dir, err := credentialDirectory(s.home, true)
	if err != nil {
		return err
	}
	dest := filepath.Join(dir, strings.TrimPrefix(s.model.KeyEnv, decisionSecretPrefix)+".json")
	record, err := json.Marshal(decisionSecretRecord{Version: 1, URL: s.model.URL, Model: s.model.Model, Key: s.key})
	if err != nil {
		return errDecisionCredential
	}
	tmp, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return errDecisionCredential
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(record); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errDecisionCredential
	}
	// Link is a no-replace publication of complete bytes, even under a retry.
	if err = os.Link(tmp.Name(), dest); err != nil {
		if !os.IsExist(err) {
			return errDecisionCredential
		}
		existing, readErr := readDecisionKey(s.home, s.model)
		if readErr != nil || existing != s.key {
			return errDecisionCredential
		}
	}
	return nil
}
