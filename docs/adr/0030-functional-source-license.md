# 0030. License: Functional Source License with Apache-2.0 future license

Status: Accepted (2026-12-12)

## Context
The engine was Apache-2.0, which lets anyone run Prova as a hosted service and charge for it
in competition with Prova Cloud. Keeping hosted features out of the engine (ADR 0002) does not
stop that. The maintainers want self-hosting and contributions to stay easy while ruling out
competing commercial hosting.

## Decision
- From 2026-12-12 the engine is licensed under the **Functional Source License, Version 1.1,
  ALv2 Future License** (`FSL-1.1-ALv2`, `LICENSE.md`, the fsl.software template).
  Anyone may use, modify and redistribute it for any purpose other than a Competing Use:
  a commercial product or service that substitutes for Prova or offers substantially the
  same functionality. Internal use, education, research and professional services for
  licensees are permitted.
- Each version becomes available under Apache-2.0 two years after it is released.
- The Claude Code plugin (`plugins/prova`) and the agent skill (`skills/`) stay Apache-2.0,
  with their own `LICENSE` files, so anyone can install and adapt the client side freely.
- Versions released before this change remain available under Apache-2.0.
- Copyright holder: "The Prova Authors" (NOTICE). All commits so far are the maintainer's;
  contributions keep the DCO sign-off and are accepted under the project's licenses.

## Consequences
- Prova is source-available, not OSI open source, until a version's two-year date.
- Distributions by the maintainers (prova-cloud) are unaffected.
