package config

import (
	"context"
	"io/fs"
)

// Key names one document a Backend stores.
type Key string

// PolicyKey is the routing policy, stored as config.yaml by the file backend.
// The setup receipt is not a backend key: it always stays local.
const PolicyKey Key = "policy"

// ErrNotFound reports a document that does not exist yet. It is
// fs.ErrNotExist itself, so os.IsNotExist callers keep working: os.IsNotExist
// does not follow custom Is methods, so a distinct sentinel cannot satisfy it.
// Backends return it inside an *fs.PathError.
var ErrNotFound = fs.ErrNotExist

// Document is one stored policy. The kernel decodes Raw strictly; Revision is
// opaque and is the value a caller hands back to Write as expect.
type Document struct {
	Raw      []byte
	Revision string
}

// Caps describes what a Backend supports.
type Caps struct {
	Writable   bool
	Watch      bool
	MultiKeyTx bool
	Signed     bool
}

// Backend stores the routing policy. Decoding, validation, the setup receipt
// and the fail-closed reload stay in the kernel.
type Backend interface {
	// Begin opens a transaction. The file backend takes decision-setup.lock
	// and refuses at once with an ErrRoutingConflict error while another
	// holder has it.
	Begin(ctx context.Context, k Key) (Tx, error)
	// Read returns the stored document. A missing document gives an
	// *fs.PathError for which os.IsNotExist and errors.Is(err, ErrNotFound)
	// hold.
	Read(ctx context.Context, k Key) (Document, error)
	// Write is a compare-and-swap: expect is the Revision the caller read,
	// or "" to create a document that does not exist yet. A mismatch gives
	// ErrRoutingConflict.
	Write(ctx context.Context, k Key, raw []byte, expect string) (Document, error)
	// Watch sends a key once each time its document changes, until ctx ends.
	Watch(ctx context.Context, keys ...Key) (<-chan Key, error)
	Capabilities() Caps
}

// Tx is one locked read-check-commit cycle.
type Tx interface {
	// Raw is the document as read by Begin; nil when Fresh.
	Raw() []byte
	// Fresh reports that the document did not exist when Begin ran.
	Fresh() bool
	// Check fails with ErrRoutingConflict when the stored bytes, the resolved
	// storage target or the fresh state differ from what Begin saw.
	Check() error
	// Commit writes raw after Check passes. Committing the bytes Begin read
	// runs Check only and does not rewrite the document. After a successful
	// Commit, Raw and Fresh describe the committed document.
	Commit(ctx context.Context, raw []byte) error
	// Close releases the lock. It is safe to call more than once.
	Close() error
}
