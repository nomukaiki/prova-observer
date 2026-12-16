// Command seed loads a demo dataset: two repositories, open, draft, merged and closed pull
// requests with passed and failed proofs, screenshots, HTTP exchanges, logs and notes. All
// data is synthetic. With -agent it also creates an agent and prints its token, so an MCP client can connect.
//
//	go run ./cmd/seed            # uses PROVA_POSTGRES_URL and PROVA_STORAGE*
//	go run ./cmd/seed -agent Claude
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/config"
	"github.com/nomukaiki/prova-observer/pkg/db"
	"github.com/nomukaiki/prova-observer/pkg/setup"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

func main() {
	agent := flag.String("agent", "", "also create an agent with this name and print its token")
	flag.Parse()
	if err := run(context.Background(), *agent); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

type evidence struct {
	kind, title, source, text string
	step                      int
	png                       color.RGBA
	http                      *store.HTTPExchange
}

type proof struct {
	repo   string
	pr     int
	prMeta store.PullRequestMeta
	p      store.Proof
	ev     []evidence
}

var (
	green = color.RGBA{0x1f, 0x9d, 0x55, 0xff}
	red   = color.RGBA{0xd9, 0x3f, 0x3f, 0xff}
	blue  = color.RGBA{0x2f, 0x6f, 0xeb, 0xff}
)

func demo() []proof {
	checkout := store.PullRequestMeta{Title: "Add discount codes at checkout", State: "open", AuthorLogin: "demo-dev", HeadRef: "feat/discount-codes", HeadSHA: "4f2a9c1e8b7d6a5f4e3d2c1b0a9f8e7d6c5b4a39", BaseRef: "main", URL: "https://github.com/acme/shop/pull/42"}
	stock := store.PullRequestMeta{Title: "Show stock levels on product pages", State: "merged", AuthorLogin: "demo-dev", HeadRef: "feat/stock", HeadSHA: "7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8b", BaseRef: "main", URL: "https://github.com/acme/shop/pull/38"}
	drawer := store.PullRequestMeta{Title: "Try a slide-in cart drawer", State: "closed", AuthorLogin: "demo-dev", HeadRef: "spike/cart-drawer", HeadSHA: "2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f", BaseRef: "main", URL: "https://github.com/acme/shop/pull/40"}
	search := store.PullRequestMeta{Title: "Search suggestions while typing", State: "draft", AuthorLogin: "demo-dev", HeadRef: "feat/suggest", HeadSHA: "5d4c3b2a1f0e9d8c7b6a5f4e3d2c1b0a9f8e7d6c", BaseRef: "main", URL: "https://github.com/acme/shop/pull/44"}
	api := store.PullRequestMeta{Title: "Return 422 for invalid order quantities", State: "open", AuthorLogin: "demo-dev", HeadRef: "fix/order-validation", HeadSHA: "9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0c", BaseRef: "main", URL: "https://github.com/acme/orders-api/pull/7"}
	return []proof{
		{repo: "acme/shop", pr: 42, prMeta: checkout, p: store.Proof{App: "storefront",
			Title: "A valid discount code takes 10% off the order", Status: "passed", EnvironmentKind: "preview",
			EnvironmentURL: "https://pr-42.shop-preview.example.com", EnvironmentLabel: "Chrome 131, seeded catalogue",
			Summary: "Checkout accepts the code `SAVE10` and shows the reduced total before payment.", Preconditions: "Seeded test user demo@example.com with one item (49.00) in the cart.",
			ExpectedResult: "Total drops from 49.00 to 44.10 and the code is shown under the total.", ActualResult: "Total shows 44.10 with “SAVE10 (−4.90)”.",
			CommitSHA: checkout.HeadSHA, AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{
				{Action: "Open /checkout as demo@example.com", Expected: "Order total 49.00", Actual: "Order total 49.00", Status: "passed"},
				{Action: "Enter SAVE10 in Discount code and press Apply", Expected: "Total 44.10, code listed", Actual: "Total 44.10, code listed", Status: "passed"},
			}},
			ev: []evidence{
				{kind: "screenshot", title: "Checkout before the code", source: "synthetic", step: 1, png: blue},
				{kind: "screenshot", title: "Checkout with SAVE10 applied", source: "synthetic", step: 2, png: green},
				{kind: "http_exchange", title: "POST /api/cart/discount", source: "synthetic", step: 2, http: &store.HTTPExchange{
					Method: "POST", URL: "https://pr-42.shop-preview.example.com/api/cart/discount", RequestHeaders: [][2]string{{"Content-Type", "application/json"}},
					RequestBody: `{"code":"SAVE10"}`, Status: 200, ResponseHeaders: [][2]string{{"Content-Type", "application/json"}},
					ResponseBody: "{\n  \"subtotal\": \"49.00\",\n  \"discount\": {\"code\": \"SAVE10\", \"amount\": \"4.90\"},\n  \"total\": \"44.10\"\n}", DurationMS: 84}},
			}},
		{repo: "acme/shop", pr: 42, prMeta: checkout, p: store.Proof{App: "storefront",
			Title: "An expired code shows an error and keeps the total", Status: "passed", EnvironmentKind: "preview",
			EnvironmentURL: "https://pr-42.shop-preview.example.com", ExpectedResult: "Message “This code has expired”, total unchanged.",
			ActualResult: "Message shown, total stays 49.00.", CommitSHA: checkout.HeadSHA, AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{{Action: "Apply code SPRING23 (expired)", Expected: "Error message, total 49.00", Actual: "Error message, total 49.00", Status: "passed"}}},
			ev: []evidence{{kind: "screenshot", title: "Expired code error", source: "synthetic", step: 1, png: red}},
		},
		{repo: "acme/shop", pr: 42, prMeta: checkout, p: store.Proof{App: "storefront",
			Title: "The discount survives a page reload", Status: "failed", EnvironmentKind: "local", EnvironmentLabel: "make dev, Firefox 133",
			ExpectedResult: "After reload the total is still 44.10.", ActualResult: "After reload the total is back to 49.00; the code is lost.",
			CommitSHA: "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b", AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{
				{Action: "Apply SAVE10", Expected: "Total 44.10", Actual: "Total 44.10", Status: "passed"},
				{Action: "Reload the page", Expected: "Total 44.10", Actual: "Total 49.00", Status: "failed"},
			}},
			ev: []evidence{
				{kind: "log", title: "Browser console after reload", source: "synthetic", step: 2, text: "[cart] restoring session cart 8f1c\n[cart] discount not found in session (key cart.discount)\n[cart] total recalculated: 49.00"},
				{kind: "note", title: "Likely cause", source: "synthetic", text: "The discount is kept in component state only. Persist it with the cart session (`cart.discount`) so reloads keep it."},
			}},
		{repo: "acme/shop", pr: 44, prMeta: search, p: store.Proof{App: "storefront",
			Title: "Typing three letters shows up to five suggestions", Status: "draft", EnvironmentKind: "local", EnvironmentLabel: "make dev, Chrome 131",
			CommitSHA: search.HeadSHA, AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{{Action: "Type “shi” in the search box", Expected: "Up to five suggestions"}}},
			ev: []evidence{{kind: "screenshot", title: "Suggestions under the search box", source: "synthetic", step: 1, png: blue}},
		},
		{repo: "acme/shop", pr: 38, prMeta: stock, p: store.Proof{App: "storefront",
			Title: "Product pages show “Only 3 left” under five items", Status: "passed", EnvironmentKind: "preview",
			EnvironmentURL: "https://pr-38.shop-preview.example.com", CommitSHA: stock.HeadSHA, AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{{Action: "Open a product with stock 3", Expected: "“Only 3 left”", Actual: "“Only 3 left”", Status: "passed"}}},
			ev: []evidence{{kind: "screenshot", title: "Low stock label", source: "synthetic", step: 1, png: green}},
		},
		{repo: "acme/shop", pr: 40, prMeta: drawer, p: store.Proof{App: "storefront",
			Title: "The cart drawer opens from every page", Status: "blocked", EnvironmentKind: "local",
			ActualResult: "Blocked: the drawer overlaps the cookie banner on mobile.", CommitSHA: drawer.HeadSHA, AuthorKind: "agent", AuthorID: "demo", AuthorName: "Demo agent (for demo@example.com)",
			Steps: []store.Step{{Action: "Add an item on the home page", Expected: "The drawer slides in", Actual: "Hidden behind the banner", Status: "blocked"}}},
			ev: []evidence{{kind: "screenshot", title: "Drawer behind the banner", source: "synthetic", step: 1, png: red}},
		},
		{repo: "acme/orders-api", pr: 7, prMeta: api, p: store.Proof{
			Title: "Quantity 0 is rejected with 422", Status: "passed", EnvironmentKind: "ci", EnvironmentLabel: "GitHub Actions, ubuntu-24.04",
			ExpectedResult: "422 with a field error for quantity.", ActualResult: "422 {\"errors\":{\"quantity\":\"must be at least 1\"}}",
			CommitSHA: api.HeadSHA, AuthorKind: "ci", AuthorID: "demo-ci", AuthorName: "acme/orders-api CI",
			Steps: []store.Step{{Action: "POST /orders with quantity 0", Expected: "422", Actual: "422", Status: "passed"}}},
			ev: []evidence{
				{kind: "http_exchange", title: "POST /orders quantity 0", source: "", step: 1, http: &store.HTTPExchange{
					Method: "POST", URL: "http://localhost:3000/orders", RequestBody: `{"sku":"TSHIRT-M","quantity":0}`, Status: 422,
					ResponseBody: `{"errors":{"quantity":"must be at least 1"}}`, DurationMS: 12}},
			}},
	}
}

func screenshot(accent color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 640, 400))
	fill := func(x0, y0, x1, y1 int, c color.Color) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.Set(x, y, c)
			}
		}
	}
	fill(0, 0, 640, 400, color.RGBA{0xf7, 0xf7, 0xf8, 0xff})
	fill(0, 0, 640, 48, color.RGBA{0x22, 0x24, 0x2a, 0xff})
	fill(40, 80, 400, 104, color.RGBA{0xdd, 0xde, 0xe2, 0xff})
	fill(40, 120, 340, 140, color.RGBA{0xe6, 0xe7, 0xea, 0xff})
	fill(40, 160, 600, 220, accent)
	fill(440, 300, 600, 340, color.RGBA{0x22, 0x24, 0x2a, 0xff})
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func run(ctx context.Context, agentName string) error {
	pg, err := db.Postgres(ctx)
	if err != nil {
		return err
	}
	defer pg.Close()
	st := store.New(pg)
	var blobs blob.Store
	switch config.String("PROVA_STORAGE", "local") {
	case "local":
		blobs, err = blob.NewLocal(config.String("PROVA_STORAGE_DIR", "./data/blobs"))
	case "gcs":
		blobs, err = blob.NewGCS(ctx, blob.GCSOptions{Bucket: os.Getenv("PROVA_GCS_BUCKET"), Prefix: os.Getenv("PROVA_GCS_PREFIX"), Endpoint: os.Getenv("PROVA_GCS_ENDPOINT")})
	default:
		err = errors.New("PROVA_STORAGE must be local or gcs")
	}
	if err != nil {
		return err
	}
	org, err := st.EnsureDefaultOrg(ctx, config.String("PROVA_TEAM_NAME", "Prova"))
	if err != nil {
		return fmt.Errorf("default team (run migrate first): %w", err)
	}
	if existing, _, err := st.ListProofs(ctx, org.ID, store.ProofFilter{Owner: "acme", Name: "shop", PageSize: 1}); err == nil && len(existing) > 0 {
		fmt.Println("demo data already present; skipping proofs")
	} else {
		for _, d := range demo() {
			if err := seedProof(ctx, st, blobs, org.ID, d); err != nil {
				return err
			}
		}
		fmt.Printf("seeded %d demo proofs in acme/shop and acme/orders-api\n", len(demo()))
	}
	if agentName != "" {
		tok, err := tokens.New(tokens.Agent)
		if err != nil {
			return err
		}
		if _, err := st.CreateTokenAgent(ctx, org.ID, uuid.Nil, agentName, tok.PublicID, tok.SecretHash, nil); err != nil {
			return err
		}
		public := config.String("PROVA_PUBLIC_URL", "http://localhost:8080")
		prompt := setup.Render(setup.Options{PublicURL: public, MCPURL: public + "/mcp", Token: true, Client: setup.ClientFromName(agentName)})
		fmt.Printf("\nAgent %q created. Set its token in the agent's environment (shown only once):\n\n  export PROVA_TOKEN=%s\n\nThen give it this prompt:\n\n%s\n", agentName, tok.String(), prompt)
	}
	return nil
}

func seedProof(ctx context.Context, st *store.Store, blobs blob.Store, org uuid.UUID, d proof) error {
	d.p.OrgID = org
	if d.p.App != "" {
		a, err := st.EnsureApp(ctx, org, d.p.App)
		if err != nil {
			return err
		}
		d.p.App = a.Name
	}
	id, err := st.CreateProof(ctx, d.p)
	if err != nil {
		return err
	}
	owner, name, _ := store.SplitRepo(d.repo)
	repo, err := st.EnsureRepository(ctx, org, owner, name)
	if err != nil {
		return err
	}
	prID, err := st.EnsurePullRequest(ctx, org, repo, d.pr)
	if err != nil {
		return err
	}
	if err := st.UpdatePullRequestMeta(ctx, prID, d.prMeta); err != nil {
		return err
	}
	if err := st.Link(ctx, id, repo.ID, &prID, d.p.CommitSHA); err != nil {
		return err
	}
	for _, e := range d.ev {
		ev := store.Evidence{ID: store.NewEvidenceID(), OrgID: org, ProofID: id, Step: e.step, Kind: e.kind, Title: e.title, DataSource: e.source, Text: e.text, HTTP: e.http}
		switch {
		case e.kind == "screenshot":
			ev.StorageKey, ev.ContentType = org.String()+"/"+id.String()+"/"+ev.ID.String(), "image/png"
			info, err := blobs.Put(ctx, ev.StorageKey, bytes.NewReader(screenshot(e.png)), "image/png")
			if err != nil {
				return err
			}
			ev.SizeBytes, ev.SHA256 = info.Size, info.SHA256
		case e.http != nil:
			ev.ContentType = "application/json"
		case e.kind == "note":
			ev.ContentType = "text/markdown"
		default:
			ev.ContentType = "text/plain"
		}
		if _, err := st.CreateEvidence(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}
