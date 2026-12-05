package tokens

import "testing"

func TestRoundTrip(t *testing.T) {
	for _, kind := range []string{Agent, API, Upload} {
		tok, err := New(kind)
		if err != nil {
			t.Fatal(err)
		}
		if KindOf(tok.String()) != kind {
			t.Fatalf("KindOf(%q) != %q", tok.String(), kind)
		}
		pub, sec, err := Parse(kind, tok.String())
		if err != nil || pub != tok.PublicID || sec != tok.Secret {
			t.Fatalf("parse: %q %q %v", pub, sec, err)
		}
		if !Equal(sec, tok.SecretHash) || Equal(sec+"x", tok.SecretHash) {
			t.Fatal("hash comparison")
		}
		if _, _, err := Parse("zzz", tok.String()); err == nil {
			t.Fatal("parsed with the wrong kind")
		}
	}
}

func TestFromAuthorization(t *testing.T) {
	cases := map[string]string{"Bearer abc": "abc", "bearer  abc ": "abc", "Basic abc": "", "": ""}
	for in, want := range cases {
		if got := FromAuthorization(in); got != want {
			t.Errorf("FromAuthorization(%q) = %q, want %q", in, got, want)
		}
	}
}
