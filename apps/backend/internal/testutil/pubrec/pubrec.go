// Package pubrec records what the code under test publishes. It imports no
// other package of ours, so any package's tests can use it.
package pubrec

import (
	"context"
	"slices"
	"sync"
)

// Event is one Publish call.
type Event struct {
	Topic   string
	Payload any
}

// Publisher is a core.EventPublisher that records every call and returns Err.
type Publisher struct {
	Err error

	mu     sync.Mutex
	events []Event
}

func (p *Publisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, Event{topic, payload})
	return p.Err
}

// Events returns the calls so far.
func (p *Publisher) Events() []Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

// Reset forgets the calls so far.
func (p *Publisher) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = nil
}

// Topics returns the topic of every call whose payload is a T.
func Topics[T any](p *Publisher) []string {
	var out []string
	for _, e := range p.Events() {
		if _, ok := e.Payload.(T); ok {
			out = append(out, e.Topic)
		}
	}
	return out
}

// Payloads returns the payload of every call that published a T.
func Payloads[T any](p *Publisher) []T {
	var out []T
	for _, e := range p.Events() {
		if v, ok := e.Payload.(T); ok {
			out = append(out, v)
		}
	}
	return out
}
