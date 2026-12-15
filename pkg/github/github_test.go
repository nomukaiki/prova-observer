package github

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"strings"
	"testing"
)

func TestRenderComment(t *testing.T) {
	body := RenderComment("https://github.com/acme/shop/pull/1", []ProofRow{
		{Title: "Checkout | rejects expired cards", Status: "passed", Environment: "preview", PreviewURL: "https://pr-1.preview.example", Evidence: 3, URL: "https://prova.example/#/proofs/1", Author: "Claude (for a@b.c)"},
		{Title: "Refund <script>", Status: "failed", Environment: "local", Evidence: 1, Sensitive: true, URL: "https://prova.example/#/proofs/2"},
	})
	for _, want := range []string{Marker, "2 proofs (1 passed, 1 failed)", "Checkout \\| rejects", "[preview](https://pr-1.preview.example)", "possibly sensitive", "&lt;script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("comment lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "@") || !strings.Contains(body, "<sub>Claude</sub>") {
		t.Errorf("comment must name the agent without its sponsor's e-mail address:\n%s", body)
	}
	if !strings.Contains(RenderComment("", nil), "No proofs") {
		t.Error("empty comment")
	}
}

func TestHideEmails(t *testing.T) {
	for in, want := range map[string]string{
		"Claude (for ana.lima+x@example.co.uk)":                "Claude",
		"Claude Code (for ana@example.com) · approved by Joao": "Claude Code · approved by Joao",
		"Claude (for Ana Lima)":                                "Claude (for Ana Lima)",
		"approved by ana@example.com":                          "approved by someone",
		"no address here, just @mentions":                      "no address here, just @mentions",
	} {
		if got := HideEmails(in); got != want {
			t.Errorf("HideEmails(%q) = %q, want %q", in, got, want)
		}
	}
	body := RenderHandoff(Handoff{ProofID: "p1", Title: "t", URL: "u", Verdict: "approved", Reviewer: "ana@example.com"})
	if strings.Contains(body, "@example") {
		t.Errorf("hand-off shows an e-mail address:\n%s", body)
	}
}

func TestSignatureAndJWT(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := NewApp(42, strings.ReplaceAll(string(pemKey), "\n", `\n`), "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write([]byte("payload"))
	if !app.VerifySignature([]byte("payload"), "sha256="+hex.EncodeToString(m.Sum(nil))) {
		t.Fatal("valid signature rejected")
	}
	if app.VerifySignature([]byte("other"), "sha256="+hex.EncodeToString(m.Sum(nil))) {
		t.Fatal("invalid signature accepted")
	}
	j, err := app.jwt()
	if err != nil || strings.Count(j, ".") != 2 {
		t.Fatalf("jwt = %q, %v", j, err)
	}
}

func TestRenderHandoff(t *testing.T) {
	body := RenderHandoff(Handoff{ProofID: "p1", Title: "Calls [iOS] <b>", URL: "https://prova.example/proofs/p1", Verdict: "changes_requested", Reviewer: "Joao", OpenComments: 2})
	for _, want := range []string{HandoffMarker, "changes requested", "**Joao** requested changes", `\[iOS\] &lt;b&gt;`, "2 open review comments", "`get_proof` for proof `p1`"} {
		if !strings.Contains(body, want) {
			t.Errorf("hand-off lacks %q:\n%s", want, body)
		}
	}
	if strings.HasPrefix(body, Marker) {
		t.Error("hand-off must not look like the summary comment, which is edited in place")
	}
	rej := RenderHandoff(Handoff{ProofID: "p2", Verdict: "rejected"})
	for _, want := range []string{"proof rejected", "**A reviewer** rejected the proof"} {
		if !strings.Contains(rej, want) {
			t.Errorf("rejection lacks %q:\n%s", want, rej)
		}
	}
	if strings.Contains(rej, "open review comment") {
		t.Error("no open comments: the comment should not mention them")
	}
	ok := RenderHandoff(Handoff{ProofID: "p3", Verdict: "approved", Reviewer: "Joao"})
	for _, want := range []string{HandoffMarker, "Prova: proof approved", "**Joao** approved the proof", "nothing to change"} {
		if !strings.Contains(ok, want) {
			t.Errorf("approval lacks %q:\n%s", want, ok)
		}
	}
	if strings.Contains(ok, "get_proof") {
		t.Error("an approval without open comments gives the agent nothing to read")
	}
	if withComments := RenderHandoff(Handoff{ProofID: "p4", Verdict: "approved", OpenComments: 1}); !strings.Contains(withComments, "`get_proof` for proof `p4`") {
		t.Errorf("an approval with open comments should send the agent to get_proof:\n%s", withComments)
	}
}
