package live

import (
	"encoding/json"
	"testing"
)

func TestTopics(t *testing.T) {
	b := NewBroker()
	a, c := b.Subscribe(), b.Subscribe()
	c.Join("system:1")
	b.Publish("", "hello", 1)
	b.Publish("system:1", "containers", 2)
	if len(a.C) != 1 || len(c.C) != 2 {
		t.Fatalf("a=%d c=%d", len(a.C), len(c.C))
	}
	var m Message
	_ = json.Unmarshal(<-a.C, &m)
	if m.Type != "hello" {
		t.Fatalf("got %+v", m)
	}
	b.Unsubscribe(a)
	if b.Count() != 1 {
		t.Fatal("unsubscribe failed")
	}
	// A full queue drops instead of blocking.
	for i := 0; i < 1000; i++ {
		b.Publish("", "x", i)
	}
}
