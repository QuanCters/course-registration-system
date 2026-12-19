# Course Registration Web (`web/`)

Next.js App Router frontend and thin BFF proxy for `course-registration-system`.

This service deploys independently from `cmd/api`: the Go API server does not serve or embed assets from `web/`. All browser authentication uses `HttpOnly` cookies issued by the Next.js BFF (`/api/auth/login`, `/api/auth/logout`) backed by Go's `BearerAuth` + PostgreSQL sessions. Static assets under `web/public/` (`hcmut.png`, `Lock.svg`) must be copied into `.next/standalone/public` for standalone server runs (handled in `web/Dockerfile` and `scripts/run_web_e2e.sh`).

## Local Commands

```bash
pnpm --dir web install
pnpm --dir web dev
pnpm --dir web typecheck
pnpm --dir web lint
pnpm --dir web test
pnpm --dir web build
```

Root `Makefile` targets: `make web-install`, `make web-check`, `make web-e2e`, and `make bench-bff`.

See [docs/ui.md](../docs/ui.md) for the UI architecture, visual design tokens, BFF flow, and testing guide, and [web/AGENTS.md](AGENTS.md) for frontend invariants.
