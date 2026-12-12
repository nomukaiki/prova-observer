package live

import (
	"testing"

	"github.com/google/uuid"
)

func TestHubRoutesTopicsByTeam(t *testing.T) {
	h := NewHub(nil, nil)
	a, b := uuid.New(), uuid.New()
	chA, stopA := h.Subscribe(a)
	defer stopA()
	chB, stopB := h.Subscribe(b)
	defer stopB()

	h.Publish(a, TopicProofs)
	if got := <-chA; got != TopicProofs {
		t.Fatalf("team A got %q, want %q", got, TopicProofs)
	}
	select {
	case got := <-chB:
		t.Fatalf("team B got %q from team A's change", got)
	default:
	}
}

func TestHubSlowSubscriberGetsReloadEverything(t *testing.T) {
	h := NewHub(nil, nil)
	org := uuid.New()
	ch, stop := h.Subscribe(org)
	defer stop()
	for range 100 {
		h.Publish(org, TopicPulls)
	}
	var last string
	for len(ch) > 0 {
		last = <-ch
	}
	if last != TopicAll {
		t.Fatalf("last topic after overflow = %q, want %q", last, TopicAll)
	}
}

func TestHubCloseEndsSubscriptions(t *testing.T) {
	h := NewHub(nil, nil)
	ch, stop := h.Subscribe(uuid.New())
	h.close()
	if _, ok := <-ch; ok {
		t.Fatal("channel still open after close")
	}
	stop() // no double close
	ch2, _ := h.Subscribe(uuid.New())
	if _, ok := <-ch2; ok {
		t.Fatal("subscribing to a closed hub returns an open channel")
	}
}
