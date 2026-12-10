package mcpserver

import (
	"strings"
	"testing"
)

func TestRenderSection(t *testing.T) {
	p := proofView{
		Title: "Saving [settings] shows a banner", Status: "passed", URL: "https://prova.test/proofs/1",
		Environment: "preview", EnvironmentURL: "https://pr-4.preview.test", CommitSHA: "0123456789abcdef",
		Sensitivity: "possibly_sensitive", ActualResult: "The banner appeared.",
		Steps: []stepView{{Number: 1, Action: "Open /settings"}, {Number: 2, Action: "Click Save"}},
		Evidence: []evidenceView{
			{Kind: "screenshot", Step: 2, Title: "Banner", EmbedURL: "https://prova.test/embed/a/s.png"},
			{Kind: "video", Step: 0, Title: "Walkthrough", SizeBytes: 3 << 20, EmbedURL: "https://prova.test/embed/b/s.mp4"},
			{Kind: "screenshot", Step: 1, DataSource: "production"},
			{Kind: "http_exchange"},
		},
	}
	got := renderSection([]proofView{p})
	for _, want := range []string{
		"## Proof\n",
		"### ✅ [Saving \\[settings\\] shows a banner](https://prova.test/proofs/1)",
		"**passed** · ran in [preview](https://pr-4.preview.test) · commit `0123456` · possibly sensitive data",
		"The banner appeared.",
		"![Step 2: Click Save · Banner](https://prova.test/embed/a/s.png)",
		"▶️ [Video: Walkthrough](https://prova.test/embed/b/s.mp4) (3.0 MB)",
		"_2 more evidence items are in [Prova](https://prova.test/proofs/1)._",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("section lacks %q:\n%s", want, got)
		}
	}
	if renderSection(nil) != "" {
		t.Error("no proofs, no section")
	}
}

func TestRepoNumber(t *testing.T) {
	for _, in := range []PullRequestIn{
		{URL: "https://github.com/acme/web/pull/42"},
		{URL: "https://github.com/acme/web/pull/42/files"},
		{Repository: "acme/web", Number: 42},
	} {
		repo, n, err := in.repoNumber()
		if err != nil || repo != "acme/web" || n != 42 {
			t.Errorf("%+v: %s %d %v", in, repo, n, err)
		}
	}
	if _, _, err := (PullRequestIn{URL: "https://example.com/x"}).repoNumber(); err == nil {
		t.Error("want an error for a non-GitHub URL")
	}
}
