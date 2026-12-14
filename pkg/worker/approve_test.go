package worker

import (
	"testing"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

func TestOutdated(t *testing.T) {
	for _, c := range []struct {
		proof, head string
		want        bool
	}{
		{"", "abc1234", false},
		{"abc1234", "", false},
		{"abc1234", "abc1234def", false},
		{"ABC1234DEF", "abc1234", false},
		{"abc1234", "def5678", true},
	} {
		if got := Outdated(store.Proof{CommitSHA: c.proof}, store.PullRequest{HeadSHA: c.head}); got != c.want {
			t.Errorf("Outdated(%q, %q) = %v", c.proof, c.head, got)
		}
	}
}
