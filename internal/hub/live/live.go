// Package live fans out real-time updates to browser tabs. Each tab holds one
// WebSocket; messages carry a type so many streams share that one socket.
package live

import (
	"encoding/json"
	"sync"
	"time"
)

// Message is what a browser receives.
type Message struct {
	Type    string `json:"type"`
	Topic   string `json:"topic,omitempty"`
	Payload any    `json:"payload"`
}

// Broker delivers published messages to subscribers.
type Broker struct {
	mu   sync.RWMutex
	subs map[*Sub]struct{}
}

// NewBroker returns an empty broker.
func NewBroker() *Broker { return &Broker{subs: map[*Sub]struct{}{}} }

// Sub is one browser connection. Messages on the global topic ("") always
// arrive; other topics only after Join.
type Sub struct {
	C      chan []byte
	mu     sync.Mutex
	topics map[string]bool
}

// Subscribe registers a new subscriber with a bounded queue.
func (b *Broker) Subscribe() *Sub {
	s := &Sub{C: make(chan []byte, 256), topics: map[string]bool{}}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s
}

// Unsubscribe removes a subscriber.
func (b *Broker) Unsubscribe(s *Sub) {
	b.mu.Lock()
	delete(b.subs, s)
	b.mu.Unlock()
}

// Send queues a message for this subscriber only. It reports false when the
// queue is full and the message was dropped.
func (s *Sub) Send(typ string, payload any) bool {
	data, err := json.Marshal(Message{Type: typ, Payload: payload})
	if err != nil {
		return false
	}
	select {
	case s.C <- data:
		return true
	default:
		return false
	}
}

// SendWait is Send for messages that must arrive (e.g. end markers): it
// waits up to d for room in the queue.
func (s *Sub) SendWait(typ string, payload any, d time.Duration) bool {
	data, err := json.Marshal(Message{Type: typ, Payload: payload})
	if err != nil {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case s.C <- data:
		return true
	case <-t.C:
		return false
	}
}

// Join adds a topic to the subscriber.
func (s *Sub) Join(topic string) {
	s.mu.Lock()
	s.topics[topic] = true
	s.mu.Unlock()
}

// Leave removes a topic from the subscriber.
func (s *Sub) Leave(topic string) {
	s.mu.Lock()
	delete(s.topics, topic)
	s.mu.Unlock()
}

func (s *Sub) wants(topic string) bool {
	if topic == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.topics[topic]
}

// Publish sends a message to every interested subscriber. A subscriber whose
// queue is full misses the message rather than slowing everyone down; the UI
// refetches on reconnect, and the next update supersedes the missed one.
func (b *Broker) Publish(topic, typ string, payload any) {
	data, err := json.Marshal(Message{Type: typ, Topic: topic, Payload: payload})
	if err != nil {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		if !s.wants(topic) {
			continue
		}
		select {
		case s.C <- data:
		default:
		}
	}
}

// Count returns the number of connected subscribers.
func (b *Broker) Count() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
