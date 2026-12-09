package broker

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ryanhelms/harness-router/internal/kernel/slots"
)

// hotPath builds the full checked path: a labelled slot, a granted local
// contributor, a validator and a span hook.
func hotPath(tb testing.TB) *Broker {
	tb.Helper()
	r := slots.New()
	if err := r.AddPlugin(slots.Plugin{ID: "voter", Tier: slots.Private, Grants: []Grant{PromptRead, PromptPrivate}, Locality: LocalVerified}); err != nil {
		tb.Fatal(err)
	}
	spec := slots.SlotSpec{
		ID: "kernel.voter", Openness: slots.Extend, MinTier: slots.ThirdParty,
		Labels: []Label{Prompt},
		Validator: func(reply any) error {
			if _, ok := reply.(string); !ok {
				return errors.New("not a string")
			}
			return nil
		},
	}
	if err := slots.Declare[Handler](r, slots.Kernel, spec); err != nil {
		tb.Fatal(err)
	}
	if err := r.Contribute("voter", "kernel.voter", 1, Handler(func(context.Context, any) (any, error) { return "yes", nil })); err != nil {
		tb.Fatal(err)
	}
	if _, err := r.Resolve(nil); err != nil {
		tb.Fatal(err)
	}
	return New(r, func(Span) {})
}

// TestBrokerLatencyBudget asserts the median in-process call overhead is
// under 1 ms. The handler does no work, so the call time is the overhead.
// It asserts the median, not the maximum, so a loaded machine cannot flake it.
func TestBrokerLatencyBudget(t *testing.T) {
	const n = 1000
	b := hotPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	labels := []Label{Private}
	durations := make([]time.Duration, n)
	for i := range durations {
		start := time.Now()
		replies, err := b.Call(ctx, slots.Kernel, "kernel.voter", labels, "req")
		durations[i] = time.Since(start)
		if err != nil || len(replies) != 1 || replies[0].Err != nil {
			t.Fatalf("call %d: %+v, %v", i, replies, err)
		}
	}
	slices.Sort(durations)
	median := durations[n/2]
	t.Logf("median broker overhead over %d calls: %v (p99 %v)", n, median, durations[n*99/100])
	if median >= time.Millisecond {
		t.Fatalf("median broker overhead %v, want under 1ms", median)
	}
}

func BenchmarkBrokerCall(b *testing.B) {
	br := hotPath(b)
	ctx := context.Background()
	labels := []Label{Private}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := br.Call(ctx, slots.Kernel, "kernel.voter", labels, "req"); err != nil {
			b.Fatal(err)
		}
	}
}
