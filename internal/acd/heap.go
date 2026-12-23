package acd

import "time"

type eventKind int

const (
	evRingExpand eventKind = iota + 1
	evAnswer
	evComplete
	evACWEnd
	evPreferredFallback
	// Realism events (G0); appended so existing kinds keep their numbers.
	evAbandon
	evRepeatCall
)

type scheduledEvent struct {
	at            time.Time
	seq           uint64
	kind          eventKind
	interactionID string
	agentID       string
	ring          int
}

// eventHeap is a deterministic min-heap ordered by timestamp, then sequence number.
type eventHeap []scheduledEvent

func (h eventHeap) Len() int { return len(h) }

func (h eventHeap) Less(i, j int) bool {
	if !h[i].at.Equal(h[j].at) {
		return h[i].at.Before(h[j].at)
	}
	return h[i].seq < h[j].seq
}

func (h eventHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *eventHeap) Push(x any) {
	*h = append(*h, x.(scheduledEvent))
}

func (h *eventHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}
