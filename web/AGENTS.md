# web/AGENTS.md

Frontend conventions for the Next.js (`web/`) service of `course-registration-system`.

## Stack

- Next.js App Router (`output: "standalone"`), strict TypeScript (`strict: true`), Tailwind CSS v4, Radix UI primitives, Zustand (client UI state only), TanStack Query (server state), and `web/src/locales/{vi,en}/*.json` i18n.
- Testing: Vitest + React Testing Library (`pnpm test`) and Playwright (`pnpm test:e2e`).

## Non-Negotiable Frontend & BFF Invariants

1. **BFF-only authentication (`HttpOnly` cookie)**:
   - Never expose `access_token` to browser JavaScript. `POST /api/auth/login` sets `__Host-session` (`Secure=true` in HTTPS prod; `cr_session` with `Secure=false` when `AUTH_COOKIE_SECURE=false` for local HTTP) and returns only `{"authenticated": true, "expires_at": "..."}`.
   - Never store tokens in Zustand, `localStorage`, `sessionStorage`, query params, or logs.
2. **Thin BFF & explicit allowlist**:
   - Never reimplement credit limits, capacity, prerequisites, schedule conflicts, or RBAC in TypeScript.
   - `/api/v1/[...path]` must only forward explicitly allowlisted student methods/paths and positive integer IDs.
   - Mutating BFF routes (`POST`, `PUT`, `PATCH`, `DELETE`) must verify `Sec-Fetch-Site !== "cross-site"`, `Origin`/`Referer` against `APP_ORIGIN` (or trusted forwarded origin when `BFF_TRUST_PROXY=true`), and `X-CSRF-Protection: 1`.
   - Forward `X-Forwarded-For` / `X-Real-IP` to Go only when `BFF_TRUST_PROXY=true`.
   - On Go `401`, the BFF clears the session cookie; browser `apiClient` clears `queryClient` cache, resets UI store, and redirects to `/login`.
3. **Zustand vs TanStack Query boundary**:
   - TanStack Query owns all server state (`me`, `semesters`, `offerings`, `sections`, `enrollments/details`).
   - Zustand owns only local UI state (`selectedSemesterId`, `selectedOfferingId`, `selectedSectionId`, `selectedLabId`, `lastReceipt`, `syncRecoveryStatus`, `syncRecoveryMessage`).
   - Search query `q` and pagination `page` live in URL search params.
4. **Registration safety (M1.5)**:
   - `useRequestSectionMutation` and `useCancelEnrollmentMutation` MUST set `retry: false` and MUST NOT apply optimistic updates.
   - Disable action buttons while mutations are `isPending` or while `syncRecoveryStatus` is `'syncing'` or `'sync_failed'`.
   - On network failure, client `15s` abort (`network_uncertain`), `502`, BFF `12s` `504 gateway_timeout`, or `409 concurrency_conflict`, automatically refetch `enrollments/details` and `sections` (and `offerings`) before unlocking — never auto-resend `POST /api/v1/registrations` or `POST /api/v1/registrations/cancel`.
5. **i18n & accessibility**:
   - Default locale is `vi`; keep `web/src/locales/vi/*.json` and `web/src/locales/en/*.json` 100% key-synchronized (verified by `i18n.test.ts`).
   - Translate errors by stable backend error codes (`P1xxx`, `concurrency_conflict`, etc.) with fallback to server detail.
   - Use accessible Radix UI primitives (`Select`, `AlertDialog`) for interactive controls.
