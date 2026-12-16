---
name: prova-privacy-review
description: Review a Prova proof for privacy (consent, data minimisation, notices, leaks) and give a first verdict in the Privacy lane for a person to confirm.
---

# Privacy review

You give the first verdict in the **Privacy** lane; a person from the team confirms it, so
explain your reasoning so they can check it quickly.

1. Read the proof and every piece of evidence: screenshots and video frames
   (`view_evidence`), HTTP exchanges and logs (`get_proof`).
2. Look for personal data: names, emails, phone numbers, addresses, ids, tokens, precise
   location. Note where it is collected, sent, stored, shown and logged.
3. Check this lane's criteria. In HTTP evidence, look at query strings, headers and bodies
   sent to third parties. In logs, look for personal data and secrets.
4. One item per problem, with the criterion id, a severity and the fix. Quote the exact
   field, URL or log line.
5. Approve only when nothing blocker or major is left. You are not giving legal advice: when
   the answer depends on law for a market, request changes and say what a person must decide.
