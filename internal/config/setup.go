package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

const SetupFile = "decision-setup.json"

var ErrSetupRequired = errors.New("decision model setup required: run harness-router setup")
var errDecisionSetupBusy = fmt.Errorf("%w: another decision model setup is in progress", ErrRoutingConflict)

func (c *Config) SetupVerified() bool { return c != nil && c.setupVerified }

func (c *Config) setSetupVerified(ready bool) {
	c.setupVerified = ready
	for _, effective := range c.workspaceConfigs {
		effective.setupVerified = ready
	}
}

func (s *Store) revokeActiveSetup() {
	active := s.Load()
	if !active.SetupVerified() {
		return
	}
	next := *active
	next.setupVerified = false
	next.workspaceConfigs = make(map[string]*Config, len(active.workspaceConfigs))
	for cwd, old := range active.workspaceConfigs {
		view := *old
		view.setupVerified = false
		next.workspaceConfigs[cwd] = &view
	}
	s.Store(&next)
}

type setupRecord struct {
	Version          int       `json:"version"`
	Fingerprint      string    `json:"fingerprint"`
	VerifiedAt       time.Time `json:"verified_at"`
	PriorFingerprint string    `json:"prior_fingerprint,omitempty"`
}

func setupFingerprint(c *Config) string {
	if c == nil || len(c.Decision) == 0 {
		return ""
	}
	type selection struct {
		ID    string
		Model Model
	}
	selected := make([]selection, 0, len(c.Decision))
	for _, id := range c.Decision {
		m, ok := c.Models[id]
		if !ok {
			return ""
		}
		selected = append(selected, selection{id, m})
	}
	b, err := json.Marshal(struct {
		TierFirst  bool
		Selected   []selection
		Timeout    int
		Confidence float64
		Prompt     string
	}{c.TierFirst(), selected, c.DecisionTimeout, c.Confidence, c.DecisionPrompt})
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

// CheckSetup checks the receipt and makes sure this process can supply every
// configured decision credential. The daemon loads its private environment
// before startup. Requests read the resulting immutable Config.SetupVerified.
func CheckSetup(home string, c *Config) error {
	if err := CheckSetupReceipt(home, c); err != nil {
		return err
	}
	return checkDecisionCredentials(home, c)
}

func checkDecisionCredentials(home string, c *Config) error {
	for _, id := range c.Decision {
		if _, err := ModelCredential(context.Background(), home, c.Models[id]); err != nil {
			return ErrSetupRequired
		}
	}
	return nil
}

// CheckSetupReceipt is for native harness launchers that must not import the
// daemon's credentials. The daemon independently checks its own readiness.
func CheckSetupReceipt(home string, c *Config) error {
	if c.ValidateDecisionSelection() != nil {
		return ErrSetupRequired
	}
	want := setupFingerprint(c)
	path := filepath.Join(home, SetupFile)
	if want == "" || SecretFile(path) != nil {
		return ErrSetupRequired
	}
	f, err := os.Open(path)
	if err != nil {
		return ErrSetupRequired
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() > 4096 {
		return ErrSetupRequired
	}
	var record setupRecord
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Version != 1 || (record.Fingerprint != want && record.PriorFingerprint != want) || record.VerifiedAt.IsZero() {
		return ErrSetupRequired
	}
	return nil
}

// setupTransaction serializes CLI and dashboard verification. Recheck the
// original config contents and symlink target immediately before publishing.
type setupTransaction struct {
	home, configPath, target string
	raw                      []byte
	fresh                    bool
	lock                     *os.File
}

func beginSetup(home string) (tx *setupTransaction, err error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(home, "decision-setup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if err = lockDecisionSetup(lock); err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	tx = &setupTransaction{home: home, configPath: filepath.Join(root, "config.yaml"), lock: lock}
	tx.target, err = filepath.EvalSymlinks(tx.configPath)
	if os.IsNotExist(err) {
		tx.target = tx.configPath
	} else if err != nil {
		return nil, err
	}
	tx.raw, err = os.ReadFile(tx.target)
	tx.fresh = os.IsNotExist(err)
	if err != nil && !tx.fresh {
		return nil, err
	}
	return tx, nil
}

func (t *setupTransaction) unchanged() error {
	actual, err := filepath.EvalSymlinks(t.configPath)
	if t.fresh {
		if os.IsNotExist(err) {
			if _, err = os.Lstat(t.configPath); os.IsNotExist(err) {
				return nil
			}
		}
		return ErrRoutingConflict
	}
	if err != nil || actual != t.target {
		return ErrRoutingConflict
	}
	b, err := os.ReadFile(t.target)
	if err != nil || !bytes.Equal(b, t.raw) {
		return ErrRoutingConflict
	}
	return nil
}

func (t *setupTransaction) publish(previous, candidate *Config, encoded []byte) error {
	path := filepath.Join(t.home, SetupFile)
	record := setupRecord{Version: 1, Fingerprint: setupFingerprint(candidate), VerifiedAt: time.Now().UTC()}
	writeProof := func(r setupRecord, check func() error) error {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return atomicChecked(path, append(b, '\n'), 0600, check)
	}
	if bytes.Equal(t.raw, encoded) && !t.fresh {
		return writeProof(record, t.unchanged)
	}

	var prior []byte
	if err := SecretFile(path); err == nil {
		info, err := os.Stat(path)
		if err != nil || info.Size() > 4096 {
			return errors.New("invalid setup receipt")
		}
		prior, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	// A short-lived receipt covering both verified fingerprints lets readers
	// use the correct proof on either side of the single YAML rename. If a
	// process exits during this transition the old or new policy stays usable.
	bridge := record
	if previous != nil && CheckSetupReceipt(t.home, previous) == nil {
		bridge.PriorFingerprint = setupFingerprint(previous)
	}
	if err := writeProof(bridge, t.unchanged); err != nil {
		return err
	}
	if err := atomicChecked(t.target, encoded, 0600, t.unchanged); err != nil {
		if prior != nil {
			return errors.Join(err, Atomic(path, prior, 0600))
		}
		return errors.Join(err, os.Remove(path))
	}
	if bridge.PriorFingerprint != "" {
		// The policy and its proof are already committed. A failed compaction
		// leaves the valid transition receipt in place for recovery.
		_ = writeProof(record, nil)
	}
	return nil
}

// PrepareDashboard makes only the state required for an explicit dashboard
// launch. It never chooses or verifies a model, or repairs invalid policy.
func PrepareDashboard(home string, ensureToken func() error) error {
	if ensureToken == nil {
		return errors.New("dashboard authentication is required")
	}
	tx, err := beginSetup(home)
	if err != nil {
		return err
	}
	defer tx.lock.Close()
	if !tx.fresh {
		if _, err = decodeConfig(tx.raw); err != nil {
			return err
		}
	}
	if err = tx.unchanged(); err != nil {
		return err
	}
	if err = ensureToken(); err != nil {
		return err
	}
	if !tx.fresh {
		return tx.unchanged()
	}
	raw, err := yaml.Marshal(Unconfigured())
	if err != nil {
		return err
	}
	return atomicChecked(tx.target, raw, 0600, tx.unchanged)
}

// CompleteSetup retains CLI re-verification semantics: an explicitly
// rechecked current voter is suspended until its live probes pass.
func CompleteSetup(home, selectedID string, selected Model, verify func(*Config) error) error {
	if verify == nil {
		return ErrSetupRequired
	}
	tx, err := beginSetup(home)
	if err != nil {
		return err
	}
	defer tx.lock.Close()
	var base, c *Config
	var encoded []byte
	if tx.fresh {
		if selectedID == "" || selected == (Model{}) {
			return errors.New("select a decision provider to create this model definition")
		}
		c = Unconfigured()
		c.Models = map[string]Model{selectedID: selected}
		c.Decision = []string{selectedID}
		if err = c.Validate(); err != nil {
			return err
		}
		encoded, err = yaml.Marshal(c)
	} else {
		base, err = decodeConfig(tx.raw)
		if err != nil {
			return err
		}
		if selectedID == "" {
			c, encoded = base, tx.raw
		} else {
			p := DecisionPolicy{Models: []string{selectedID}, MinConfidence: base.Confidence, TimeoutMS: base.DecisionTimeout}
			if selected != (Model{}) {
				p.Definitions = map[string]Model{selectedID: selected}
			}
			c, encoded, err = buildDecisionPolicy(tx.raw, base, p, decodeConfig, false)
		}
	}
	if err != nil {
		return err
	}
	if err = c.ValidateDecisionSelection(); err != nil {
		return err
	}
	if err = tx.unchanged(); err != nil {
		return err
	}
	if CheckSetupReceipt(home, c) == nil {
		if err = os.Remove(filepath.Join(home, SetupFile)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err = verify(c); err != nil {
		return err
	}
	return tx.publish(base, c, encoded)
}
