package broker

import (
	"sync"
	"sync/atomic"
)

// spanQueueSize is how many spans wait for onSpan before new ones are
// dropped.
const spanQueueSize = 1024

// spanItem is a span to deliver, or, when flush is set, a marker that
// closes flush once every span queued before it has been delivered.
type spanItem struct {
	span  Span
	flush chan struct{}
}

// spanQueue hands spans to onSpan from one goroutine, so a slow or
// blocked consumer never slows a call. When the queue is full, new spans
// are dropped and counted.
type spanQueue struct {
	onSpan   func(Span)
	items    chan spanItem
	stop     chan struct{}
	stopOnce sync.Once
	dropped  atomic.Uint64
}

func newSpanQueue(onSpan func(Span)) *spanQueue {
	q := &spanQueue{
		onSpan: onSpan,
		items:  make(chan spanItem, spanQueueSize),
		stop:   make(chan struct{}),
	}
	go q.drain()
	return q
}

func (q *spanQueue) drain() {
	for {
		select {
		case <-q.stop:
			return
		case it := <-q.items:
			if it.flush != nil {
				close(it.flush)
				continue
			}
			q.onSpan(it.span)
		}
	}
}

// add queues s without blocking. It drops s when the queue is full or
// closed.
func (q *spanQueue) add(s Span) {
	select {
	case <-q.stop:
		q.dropped.Add(1)
		return
	default:
	}
	select {
	case q.items <- spanItem{span: s}:
	default:
		q.dropped.Add(1)
	}
}

// flush waits until every span queued before it reached onSpan, or until
// the queue is closed.
func (q *spanQueue) flush() {
	done := make(chan struct{})
	select {
	case q.items <- spanItem{flush: done}:
	case <-q.stop:
		return
	}
	select {
	case <-done:
	case <-q.stop:
	}
}

func (q *spanQueue) close() {
	q.stopOnce.Do(func() { close(q.stop) })
}

// DroppedSpans returns how many spans were dropped because the span queue
// was full or closed.
func (b *Broker) DroppedSpans() uint64 {
	if b.spans == nil {
		return 0
	}
	return b.spans.dropped.Load()
}

// Close stops span delivery. Spans still queued are discarded without being
// counted; spans of later calls are dropped and counted. Close does not wait for onSpan, so a blocked consumer cannot
// hold it up. It is safe to call more than once. The broker still serves
// calls after Close.
func (b *Broker) Close() {
	if b.spans != nil {
		b.spans.close()
	}
}

// flushSpans waits until every span recorded so far reached onSpan.
func (b *Broker) flushSpans() {
	if b.spans != nil {
		b.spans.flush()
	}
}
