package telco

import (
	"sync"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Hub fans CRM events out to the /v1/events streams. A slow subscriber
// loses events instead of slowing the CRM down.
type Hub struct {
	mu   sync.Mutex
	seq  int64
	subs map[chan api.CRMEvent]struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subs: map[chan api.CRMEvent]struct{}{}} }

// Publish numbers an event and sends it to every subscriber.
func (h *Hub) Publish(ev api.CRMEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	ev.Seq = h.seq
	for c := range h.subs {
		select {
		case c <- ev:
		default: // full: drop for this subscriber
		}
	}
}

// Subscribe returns a channel of events and a function that ends the
// subscription.
func (h *Hub) Subscribe(buffer int) (<-chan api.CRMEvent, func()) {
	c := make(chan api.CRMEvent, buffer)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[c]; ok {
			delete(h.subs, c)
			close(c)
		}
	}
}

// Subscribers counts open subscriptions.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// edgeFor picks the flow edge an operation travels on: tool calls of the
// voice AI arrive through MCP, everything else from an agent desktop.
func edgeFor(c Caller) api.EdgeID {
	if c.Via == ViaMCP || c.Via == ViaCallLab {
		return api.EdgeMCPCRM
	}
	return api.EdgeAgentCRM
}
