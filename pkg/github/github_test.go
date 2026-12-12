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
	if !strings.Contains(RenderComment("", nil), "No proofs") {
		t.Error("empty comment")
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
	for _, want := range []string{HandoffMarker, "changes requested", "**Joao** requested changes", `\[iOS\] &lt;b&gt;`, "2 open review comments", `supersedes "p1"`, "list_comments", "reply to each comment"} {
		if !strings.Contains(body, want) {
			t.Errorf("hand-off lacks %q:\n%s", want, body)
		}
	}
	if strings.HasPrefix(body, Marker) {
		t.Error("hand-off must not look like the summary comment, which is edited in place")
	}
	rej := RenderHandoff(Handoff{ProofID: "p2", Verdict: "rejected"})
	for _, want := range []string{"proof rejected", "**A reviewer** rejected", "does not show the change works"} {
		if !strings.Contains(rej, want) {
			t.Errorf("rejection lacks %q:\n%s", want, rej)
		}
	}
	if strings.Contains(rej, "list_comments") {
		t.Error("no open comments: the prompt should not ask to list them")
	}
}
