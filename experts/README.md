# Review experts

Review expert packages that install into a Prova application as review lanes
(see `docs/review-experts.md` and ADR 0044). Each directory is one package:

- `accessibility`: WCAG 2.2 AA (required lane, settled by an agent or a person)
- `ux-copy`: wording, errors and empty states (optional lane)
- `privacy`: consent, data minimisation, notices, leaks (required lane, a person confirms)

Install one from Applications > app > Review lanes with its GitHub location, for example
`github.com/nomukaiki/prova-observer/experts/accessibility@main`, and check your own with
`prova expert check DIR`.
