package slack

import (
	"errors"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	a := New("1.2", "secret", "")
	sealed, err := a.Seal("xoxb-123")
	if err != nil || strings.Contains(string(sealed), "xoxb") {
		t.Fatalf("seal: %q %v", sealed, err)
	}
	if got, err := a.Open(sealed); err != nil || got != "xoxb-123" {
		t.Fatalf("open: %q %v", got, err)
	}
	other := New("1.2", "rotated", "")
	if _, err := other.Open(sealed); !errors.Is(err, ErrSealed) {
		t.Fatalf("open with another secret: %v", err)
	}
	if New("", "secret", "") != nil {
		t.Fatal("an app without a client id is on")
	}
}

func TestEscape(t *testing.T) {
	if got := Escape("<a> & b"); got != "&lt;a&gt; &amp; b" {
		t.Fatal(got)
	}
}
