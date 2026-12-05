# Example agent session

A coding agent (here Claude Code) connected to Prova with an agent token, asked to prove a
change. Tool calls are shown as the agent made them; results are shortened.

> **Person:** I've pushed the discount-code feature, PR acme/shop#42. Prove it works on the
> preview deployment.

The agent reads the change, then plans two scenarios: a valid code and an expired code.

```json
create_proof {
  "title": "A valid discount code takes 10% off the order",
  "preconditions": "Seeded test user demo@example.com with one item (49.00) in the cart.",
  "steps": [
    {"action": "Open /checkout as demo@example.com", "expected": "Order total 49.00"},
    {"action": "Enter SAVE10 in Discount code and press Apply", "expected": "Total 44.10, code listed"}
  ],
  "expected_result": "Total drops from 49.00 to 44.10 and the code is shown under the total.",
  "environment": {"kind": "preview", "url": "https://pr-42.shop-preview.example.com"},
  "commit_sha": "4f2a9c1",
  "pull_requests": [{"url": "https://github.com/acme/shop/pull/42"}]
}
→ {"proof": {"id": "0193…", "status": "draft", "sensitivity": "possibly_sensitive", "url": "https://prova.example.com/proofs/0193…"}}
```

It runs the scenario in a browser and attaches what it saw, step by step:

```json
add_evidence {"proof_id": "0193…", "kind": "screenshot", "step": 1, "data_source": "synthetic",
              "title": "Checkout before the code", "content_base64": "iVBORw0KGgo…"}
add_evidence {"proof_id": "0193…", "kind": "screenshot", "step": 2, "data_source": "synthetic",
              "title": "Checkout with SAVE10 applied", "content_base64": "iVBORw0KGgo…"}
add_evidence {"proof_id": "0193…", "kind": "http_exchange", "step": 2, "data_source": "synthetic",
              "title": "POST /api/cart/discount",
              "http_exchange": {"method": "POST", "url": "https://pr-42…/api/cart/discount",
                                "request_body": "{\"code\":\"SAVE10\"}", "status": 200,
                                "response_body": "{\"total\":\"44.10\"}"}}
```

The screen recording is 40 MB, so it uses a resumable upload:

```json
start_upload {"proof_id": "0193…", "kind": "video", "data_source": "synthetic",
              "filename": "checkout.webm", "size_bytes": 41943040}
→ {"upload_url": "https://prova.example.com/uploads/0193…", "upload_token": "prova_upl_…",
   "how_to": "Run: PROVA_UPLOAD_TOKEN=… go run …/cmd/prova@latest upload … 'checkout.webm'"}
```

```bash
$ PROVA_UPLOAD_TOKEN=prova_upl_… go run github.com/nomukaiki/prova-observer/cmd/prova@latest upload https://prova.example.com/uploads/0193… checkout.webm
16777216 / 41943040 bytes
33554432 / 41943040 bytes
41943040 / 41943040 bytes
uploaded checkout.webm (41943040 bytes)
```

Finally it records the result:

```json
set_proof_status {"id": "0193…", "status": "passed", "actual_result": "Total shows 44.10 with “SAVE10 (−4.90)”."}
→ {"proof": {"status": "passed", "sensitivity": "non_production", …}, "warnings": []}
```

The second scenario fails (the discount is lost on reload), so the agent records it as
`failed` with a console log and a note on the likely cause rather than leaving it out.

> **Agent:** Two proofs are on PR #42: the valid-code scenario passed
> (https://prova.example.com/proofs/0193…), and the reload scenario failed — the discount
> is kept only in component state (https://prova.example.com/proofs/0194…).

Thirty seconds later the Prova GitHub App updates its comment on the pull request:

```
### Prova: 2 proofs (1 passed, 1 failed)
| Status | Proof | Ran in | Evidence | Data |
|---|---|---|---|---|
| ✅ passed | A valid discount code takes 10% off the order · Claude (for dana@acme.com) | [preview](https://pr-42.shop-preview.example.com) | 4 | synthetic |
| ❌ failed | The discount survives a page reload · Claude (for dana@acme.com) | local | 2 | synthetic |
```
