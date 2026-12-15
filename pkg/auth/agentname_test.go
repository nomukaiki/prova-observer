package auth

import (
	"testing"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestAgentName: an agent is named for its sponsor by display name, never by e-mail address.
func TestAgentName(t *testing.T) {
	for _, c := range []struct {
		ag   store.Agent
		want string
	}{
		{store.Agent{Name: "Claude", SponsorEmail: "ana@example.com", SponsorName: "Ana Lima"}, "Claude (for Ana Lima)"},
		{store.Agent{Name: "Claude", SponsorEmail: "ana@example.com"}, "Claude"},
		{store.Agent{Name: "Claude", SponsorEmail: "ana@example.com", SponsorName: "ana@example.com"}, "Claude"},
		{store.Agent{Name: "CI bot"}, "CI bot"},
	} {
		if got := AgentName(c.ag); got != c.want {
			t.Errorf("AgentName(%+v) = %q, want %q", c.ag, got, c.want)
		}
	}
}
