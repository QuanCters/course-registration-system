# Course Registration Web (`web/`)

Next.js App Router frontend and thin BFF proxy for `course-registration-system`.

This service deploys independently from `cmd/api`: the Go API server does not serve or embed assets from `web/`. All browser authentication uses `HttpOnly` cookies issued by the Next.js BFF (`/api/auth/login`, `/api/auth/logout`) backed by Go's `BearerAuth` + PostgreSQL sessions.

## Local Commands

```bash
pnpm --dir web install
pnpm --dir web dev
pnpm --dir web typecheck
pnpm --dir web lint
pnpm --dir web test
pnpm --dir web build
```

See `web/AGENTS.md` for frontend conventions and state ownership boundaries.
