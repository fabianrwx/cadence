// Package events provides a lightweight, thread-safe in-process pub/sub bus
// powering live SSE updates to the UI and instant wakeups for background workers.
package events

import (
	"sync"
	"time"
)

// Event is a typed domain notification streamed over SSE.
type Event struct {
	Type      string    `json:"type"`
	ProjectID string    `json:"project_id,omitempty"`
	EntityID  string    `json:"entity_id,omitempty"`
	Payload   any       `json:"payload,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type subscriber struct {
	projectID string // empty = global subscription
	ch        chan Event
}

// Bus fans out domain events without ever blocking writers.
type Bus struct {
	mu   sync.RWMutex
	subs map[uint64]*subscriber
	seq  uint64
}

func NewBus() *Bus {
	return &Bus{subs: make(map[uint64]*subscriber)}
}

// Subscribe registers a listener for projectID (or all events if projectID == "").
// Always call the returned unsubscribe function when done.
func (b *Bus) Subscribe(projectID string) (<-chan Event, func()) {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.seq++
	id := b.seq
	b.subs[id] = &subscriber{projectID: projectID, ch: ch}
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		if sub, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(sub.ch)
		}
		b.mu.Unlock()
	}
}

// Publish broadcasts ev to matching subscribers. Slow subscribers drop events
// rather than stalling domain writes.
func (b *Bus) Publish(ev Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, sub := range b.subs {
		if sub.projectID != "" && ev.ProjectID != "" && sub.projectID != ev.ProjectID {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
		}
	}
}
