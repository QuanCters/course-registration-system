# web/AGENTS.md

Frontend conventions for the Next.js (`web/`) service of `course-registration-system`. Deep UI and BFF design documentation lives in [docs/ui.md](../docs/ui.md).

## Stack

- Next.js App Router (`output: "standalone"`), strict TypeScript (`strict: true`), Tailwind CSS v4, Radix UI primitives, `lucide-react`, Zustand (client UI state only), TanStack Query (server state), and `web/src/locales/{vi,en}/*.json` i18n.
- Styling & assets: CSS `"Open Sans"` font fallback stack in `web/src/app/globals.css` (never `next/font/google`, so offline/CI `next build` stays self-contained) and static assets under `web/public/` (`hcmut.png`, `Lock.svg`) copied into `.next/standalone/public` (`web/Dockerfile`, `scripts/run_web_e2e.sh`).
- Testing: Vitest + React Testing Library (`pnpm test`) and Playwright (`pnpm test:e2e`).

## Non-Negotiable Frontend & BFF Invariants

1. **BFF-only authentication (`HttpOnly` cookie)**:
   - Never expose `access_token` to browser JavaScript. `POST /api/auth/login` sets `__Host-session` (`Secure=true` in HTTPS prod; `cr_session` with `Secure=false` when `AUTH_COOKIE_SECURE=false` for local HTTP) and returns only `{"authenticated": true, "expires_at": "..."}`.
   - Never store tokens in Zustand, `localStorage`, `sessionStorage`, query params, or logs.
2. **Thin BFF & explicit allowlist**:
   - Never reimplement credit limits, capacity, prerequisites, schedule conflicts, or RBAC in TypeScript.
   - `/api/v1/[...path]` must only forward the 9 explicitly allowlisted student methods/paths (including `GET /api/v1/registrations/requests/:requestId`) and validated positive integer / UUID identifiers.
   - Mutating BFF routes (`POST`, `PUT`, `PATCH`, `DELETE`) must verify `Sec-Fetch-Site !== "cross-site"`, `Origin`/`Referer` against `APP_ORIGIN` (or trusted forwarded origin when `BFF_TRUST_PROXY=true`), and `X-CSRF-Protection: 1`.
   - Forward `X-Forwarded-For` / `X-Real-IP` to Go only when `BFF_TRUST_PROXY=true`.
   - On Go `401`, the BFF clears the session cookie; browser `apiClient` clears `queryClient` cache, resets UI store, and redirects to `/login`.
3. **Zustand vs TanStack Query boundary**:
   - TanStack Query owns all server state (`me`, `semesters`, `offerings`, `sections`, `enrollments/details`).
   - Zustand owns only local UI state (`selectedSemesterId`, `selectedOfferingId`, `selectedSectionId`, `selectedLabId`, `lastReceipt`, `lastError`, `syncRecoveryStatus`, `syncRecoveryMessage`, `lastUncertainRequestId`, `lastUncertainOfferingId`, `listsRefreshedAfterPoll`, `unresolvedRequests`).
   - Search query `q` and pagination `page` live in URL search params; page navigation must never be overwritten by stale search debounce effects, search/filter transitions must clear `selectedOfferingId`, and stale offering cards stay locked during debounce.
4. **Registration safety (M1.5 / M1.6)**:
   - `useRequestSectionMutation` and `useCancelEnrollmentMutation` MUST set `retry: false` and MUST NOT apply optimistic updates.
   - `useSemestersQuery` schedules a boundary timer (`opens_at`/`closes_at`) adjusted by HTTP `Date` server clock offset (`getServerNowMs`) and allows focus refetch so open windows unlock automatically without F5, and error/receipt codes `P1001`/`P1014` invalidate `semesters`.
   - `SectionPicker` keeps submit buttons disabled until `enrollmentsQuery` finishes loading (`!isPending && isSuccess`) or when period/sync state blocks writes.
   - `useCancelEnrollmentMutation` receives the cancelled row's `{ enrollmentId, offeringId }` so cache invalidation updates that offering's `sections` even when another course is currently selected.
   - Distinguish `409 concurrency_conflict` (a definitively received PostgreSQL `40001` rollback: surface error banner and refresh lists without entering `sync_failed`) from uncertain network/gateway errors (`network_uncertain`, client `35s` mutation timeout holding timer through full body read, corrupted/truncated mutation JSON, `502`, BFF `28s` `504 gateway_timeout`).
   - On uncertain errors, disable actions during `'syncing'` / `'sync_failed'`, attach per-attempt UUID `request_id`, and poll `GET /api/v1/registrations/requests/:requestId` plus refetch `enrollments/details`, `sections`, and `offerings` — never auto-resend `POST`, and never report `synced` until `found=true` is confirmed (including when clicking `"Kiểm tra lại kết quả"` manually, where `requireConfirmation` MUST remain `true` and `lastUncertainRequestId` MUST be preserved on `found=false`).
   - Only offer `"Dừng chờ xác nhận"` after poll + list refetches complete (`listsRefreshedAfterPoll=true`); require `AlertDialog` confirmation, append the prior request to `"unresolvedRequests"` and transition to `"unresolved"` (never `"synced"`) keeping every unresolved `request_id` intact for sequential manual/focus verification without cancelling or re-sending POST, and transition to `"synced"` only after all queued requests confirm.
5. **i18n & non-technical student copy**:
   - Keep student-facing copy free of internal jargon (`database`, `PostgreSQL`, `BFF`, `HttpOnly`).
   - Default locale is `vi`; keep `web/src/locales/vi/*.json` and `web/src/locales/en/*.json` 100% key-synchronized (verified by `i18n.test.ts`).
   - Translate errors by stable backend error codes (`P1xxx`, `concurrency_conflict`, etc.) with fallback to server detail.
   - Use accessible Radix UI primitives (`Select`, `AlertDialog`) for interactive controls.
