package images

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/ryanhelms/harness-router/internal/plugins/private/images/media"
	sdk "github.com/ryanhelms/harness-router/sdk/go"
	"github.com/ryanhelms/harness-router/sdk/go/contract/generatev1"
	"github.com/ryanhelms/harness-router/sdk/go/contract/imageworkerv1"
	"github.com/ryanhelms/harness-router/sdk/go/data/datav1"
)

var errNotRegistered = errors.New("images: the plugin is not registered")

// run queues a local image job for a routed turn. The kernel records the
// event from the reply: its status, and the job ID in the extension.
//
// An in-process handler the kernel stopped waiting for keeps running, so
// run checks ctx before it submits: a turn whose deadline passed queues
// nothing.
func (p *Plugin) run(ctx context.Context, req generatev1.RunRequest) (generatev1.RunReply, error) {
	if err := ctx.Err(); err != nil {
		return generatev1.RunReply{}, err
	}
	r, d := req.Request, req.Decision
	m := p.Manager()
	if m == nil {
		return generatev1.RunReply{}, errNotRegistered
	}
	candidates, err := p.permitted(ctx, r, d)
	if err != nil {
		return generatev1.RunReply{}, err
	}
	requestID := ""
	if r.RequestID != nil {
		requestID = *r.RequestID
	}
	if requestID == "" {
		requestID = random()
	}
	var ext Extension
	if raw, ok := d.Extensions[ID]; ok {
		// A malformed entry leaves the size to media's default, as the
		// kernel's accessor did.
		_ = json.Unmarshal(raw, &ext)
	}
	key := sha256.Sum256([]byte(r.Harness + "\x00" + requestID))
	job := media.Request{
		Prompt: r.Prompt, Size: ext.Size, Seed: int64(binary.BigEndian.Uint32(key[:4])), IdempotencyKey: hex.EncodeToString(key[:]),
		WorkType: deref(d.WorkType), Model: d.SelectedCandidate, Candidates: candidates, Harness: r.Harness, Reason: deref(d.Reason),
	}
	if err := ctx.Err(); err != nil {
		return generatev1.RunReply{}, err
	}
	queued, err := m.Submit(r.Cwd, job)
	if err != nil {
		return refused(err), nil
	}
	link := p.JobLink(r.Cwd, queued.ID)
	text := fmt.Sprintf("Local image job %s (%s). Open the job to see its progress and PNG.", queued.ID, queued.Status)
	reply := generatev1.RunReply{Action: generatev1.ActionLocal, Status: http.StatusAccepted, Job: &generatev1.Job{ID: queued.ID}}
	if link != "" {
		text += "\n" + link
		reply.Job.URL = &link
	}
	reply.Text = &text
	// job_id is a non-content identifier: the kernel's private-turn
	// allowlist keeps it on private turns.
	if reply.Extension, err = json.Marshal(Extension{JobID: queued.ID}); err != nil {
		return generatev1.RunReply{}, err
	}
	return reply, nil
}

// refused is the reply for a job media did not accept.
func refused(err error) generatev1.RunReply {
	status, text := http.StatusServiceUnavailable, "The local image worker could not accept the request."
	switch {
	case errors.Is(err, media.ErrQueueFull):
		text = "The local image queue is full. Try again after a job finishes."
	case errors.Is(err, media.ErrConflict):
		status, text = http.StatusConflict, "This request ID belongs to a different image submission."
	case errors.Is(err, media.ErrInvalid):
		status, text = http.StatusBadRequest, "The local image worker cannot accept these image settings."
	}
	return generatev1.RunReply{Action: generatev1.ActionBlock, Text: &text, Status: int64(status)}
}

// permitted returns the decision's candidates whose images.worker
// contributor may receive this turn. The call carries the turn's labels
// itself, so a contributor without prompt.read never hears of the turn, and
// one without prompt.private and LocalVerified never hears of a private
// one. No candidate left means media accepts nothing.
func (p *Plugin) permitted(ctx context.Context, r datav1.Request, d datav1.Decision) ([]string, error) {
	b := p.broker()
	if b == nil {
		return nil, errNotRegistered
	}
	labels := []sdk.Label{sdk.Prompt}
	if d.Private {
		labels = append(labels, sdk.Private)
	}
	if r.Cwd != "" {
		labels = append(labels, sdk.WorkspacePath)
	}
	replies, err := b.Call(ctx, WorkerSlot, labels, sdk.Envelope{Method: "describe", Value: imageworkerv1.DescribeRequest{}})
	if err != nil {
		return nil, err
	}
	served := map[string]bool{}
	for _, reply := range replies {
		if reply.Err != nil {
			continue
		}
		switch v := reply.Value.(type) {
		case imageworkerv1.DescribeReply:
			served[string(v.ID)] = true
		case *imageworkerv1.DescribeReply:
			if v != nil {
				served[string(v.ID)] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(d.Chain), func(id string) bool { return !served[id] }), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// random returns a fresh request ID for a turn that sent none.
func random() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
