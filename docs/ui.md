# Frontend UI & BFF Architecture

Technical reference for the Next.js App Router frontend and thin Backend-for-Frontend (`web/`) of `course-registration-system`. For Go backend internals and PostgreSQL rules, see [architecture.md](architecture.md), [api-contracts.md](api-contracts.md), and [business-rules.md](business-rules.md).

## 1. Stack & Deployment Boundary

- **Runtime & UI**: Next.js `15.x` App Router (`output: "standalone"`), React `19`, strict TypeScript (`strict: true`), Tailwind CSS v4 (`@tailwindcss/postcss`), Radix UI primitives (`@radix-ui/react-alert-dialog`, `@radix-ui/react-select`, `@radix-ui/react-slot`), `lucide-react`, TanStack Query v5, and Zustand v5 ([web/package.json](../web/package.json)).
- **Independent deployment**: `cmd/api` does not serve or embed `web/`. In Docker ([web/Dockerfile](../web/Dockerfile)) and isolated E2E/benchmark runs ([scripts/run_web_e2e.sh](../scripts/run_web_e2e.sh)), static files under `web/public/` (`hcmut.png`, `Lock.svg`) and `.next/static` are copied into `.next/standalone` so standalone `node server.js` serves brand images directly.
- **No direct Go tokens in browser**: All browser sessions rely on `HttpOnly` cookies managed by Next.js route handlers; never embed `access_token` in client JavaScript, Zustand, Web Storage, or URLs ([web/AGENTS.md](../web/AGENTS.md)).

## 2. Routes & Entrypoints

| Route | Type | Source | Responsibility |
|---|---|---|---|
| `/` | SSR redirect | [page.tsx](../web/src/app/page.tsx) | Redirects to `/registration` when a valid format session cookie exists, otherwise `/login`. |
| `/login` | SSR page | `web/src/app/(auth)/login/page.tsx` | Checks `GO_API_BASE_URL/api/v1/me` if a session cookie exists (redirecting active sessions to `/registration`), otherwise renders `LoginForm`. |
| `/registration` | SSR page | `web/src/app/(student)/registration/page.tsx` | Redirects to `/login` when cookie is missing or upstream returns `401`/`403`; allows workspace rendering on transient upstream errors so recovery UI can surface; wraps `RegistrationWorkspace` in `<Suspense>`. |
| `POST /api/auth/login` | BFF handler | [login/route.ts](../web/src/app/api/auth/login/route.ts) | Validates CSRF + 8 KiB body limit, exchanges credentials with Go `/api/v1/login`, sets `__Host-session` / `cr_session` `HttpOnly` cookie, returns `{"authenticated": true, "expires_at": "..."}`. |
| `POST /api/auth/logout` | BFF handler | [logout/route.ts](../web/src/app/api/auth/logout/route.ts) | Validates CSRF, revokes session at Go `/api/v1/logout` best-effort, clears session cookie, returns `204`. |
| `/api/v1/[...path]` | BFF proxy | `web/src/app/api/v1/[...path]/route.ts` | Enforces the 9-route student allowlist ([bff-allowlist.ts](../web/src/lib/api/bff-allowlist.ts)), CSRF on mutations, cookie authentication, and upstream forwarding ([bff-proxy.ts](../web/src/lib/api/bff-proxy.ts)). |

## 3. Visual Design System & Layout Chrome

- **Design tokens** ([globals.css](../web/src/app/globals.css)):
  - Page surface `--background: #f6f8fb`, foreground `--foreground: #0f172a` (`color-scheme: light`).
  - Brand primary navy `--color-main: #032b91`, hover `--color-main-hover: #03257d`, secondary blue `--color-secondary: #357da7`.
  - Soft panel surfaces `--panel-bg: #ecf2fb` with border `--panel-border: #dbe6ff`; card borders `--card-border: #e5e9f0`; pill badge surface `#e7f0fb` with border `#8db5ef`.
- **Typography**: Uses CSS `"Open Sans"` font fallback stack (`globals.css`) and sets `<html lang="vi">` in [layout.tsx](../web/src/app/layout.tsx). Avoid `next/font/google` so offline and CI `next build` execution never depends on external network requests.
- **UI primitives** (`web/src/components/ui/`):
  - [button.tsx](../web/src/components/ui/button.tsx): `Button` with variants `primary` (`#032b91`), `secondary`, `danger`, `ghost` and sizes `sm`, `md`.
  - [input.tsx](../web/src/components/ui/input.tsx): `Input` styled with `#e5e9f0` border and `#032b91` focus ring.
  - [badge.tsx](../web/src/components/ui/badge.tsx): `Badge` tones `neutral`, `success`, `warning`, `danger`, `info`.
  - [select.tsx](../web/src/components/ui/select.tsx) and [alert-dialog.tsx](../web/src/components/ui/alert-dialog.tsx): accessible Radix UI wrappers for semester selection and cancellation confirmation.
- **Shared layout chrome** (`web/src/components/layout/`):
  - [AppHeader](../web/src/components/layout/app-header.tsx): navy `#032b91` top bar displaying `/hcmut.png`, application title, authenticated student summary (`full_name`, `student_code`, `major_name`), inline `Tiếng Việt` / `English` language toggle, and logout button (clearing TanStack Query cache and Zustand UI state on exit).
  - [AppFooter](../web/src/components/layout/app-footer.tsx): sticky navy footer paired with `AppHeader`.

## 4. Screen Architecture & UX Safeguards

### Login Page (`LoginForm`)
- Implemented in [login-form.tsx](../web/src/features/auth/login-form.tsx) using a two-column split layout (`AppHeader` + centered grid + `AppFooter`):
  - Left container (`#ecf2fb` wrapper around white card): username/password inputs, validation/rate-limit error alert (translating `429 Retry-After` wait time or backend error codes), and submit button.
  - Right sidebar card: registration guidance paragraphs (`auth.noticeTitle`, `auth.noticeParagraph1`–`3`) plus compliance footer note (`auth.complianceNote`).

### Registration Workspace (`RegistrationWorkspace`)
Implemented in [registration-workspace.tsx](../web/src/features/registration/registration-workspace.tsx) and orchestrated cleanly across focused feature components:

1. **[RegistrationPeriodCard](../web/src/features/registration/registration-period-card.tsx)**:
   - Displays the semester dropdown (`Select`), active period phase badge (`official`, `supplementary`, `adjustment`), and explicit permission badges (`can_register`, `can_switch`, `can_cancel`).
   - Includes a collapsible `<details>` table showing every configured period (`opens_at`, `closes_at`, computed `open`/`upcoming`/`closed` status badge).
2. **[SyncRecoveryBanner](../web/src/features/registration/sync-recovery-banner.tsx) & [ReceiptBanner](../web/src/features/registration/receipt-banner.tsx)**:
   - `SyncRecoveryBanner` surfaces explicit post-uncertainty state: `syncing` (locked UI, polling confirmation), `synced` (only once confirmed), `sync_failed` (distinguishing connection errors from `request_not_recorded`), and `unresolved` (explicit opt-in after poll + list refresh complete via `"Dừng chờ xác nhận"` `AlertDialog`).
   - Clicking primary `"Kiểm tra lại kết quả"` always enforces `requireConfirmation: true` and preserves `lastUncertainRequestId` if `found=false`; stopping wait unlocks controls without cancelling or re-sending the earlier POST while appending to `unresolvedRequests` for sequential manual/focus recheck across consecutive unresolved requests (showing count when `> 1` and only returning to `synced` once every queued request settles).
   - `ReceiptBanner` shows turn-numbered acceptance (`turn_no`, `enrollment_id`) or business rejection (`result_code`, `policy_code`) and clears stale banners on new mutations.
3. **[OfferingList](../web/src/features/offerings/offering-list.tsx)** (`lg:col-span-5`):
   - Search input debounced (`SEARCH_DEBOUNCE_MS = 300` ms) and synced with URL `?q=&page=`; search effect updates only when `searchQuery` actually changes (using `searchParamsRef`), so `handlePageChange(2)` is never overwritten back to page `1`. During `isSearchPending`, `OfferingList` shows loading state and clears `selectedOfferingId` so students cannot click stale pre-debounce offerings.
   - Displays `course_code` badge, `is_common` badge, `course_name`, credit pill (`#032b91`), section/remaining seat summary, and pagination (`OFFERINGS_PAGE_SIZE = 20`).
4. **[SectionPicker](../web/src/features/offerings/section-picker.tsx) & [EnrollmentList](../web/src/features/enrollments/enrollment-list.tsx)** (`lg:col-span-7`):
   - `SectionPicker` renders `selectedOffering.courseCode — selectedOffering.courseName` (`data-testid="selected-offering-heading"`) above the section/lab options, lecture/lab remaining seats, combined `available_seats`, and per-option action button (`data-testid="submit-option-<section>-<lab>"`).
   - Action buttons stay disabled when `!hasStudentProfile`, `enrollmentsUnavailable` (including while `enrollmentsQuery` is `isPending` / `!isSuccess` or `isError`), period permissions disallow `register`/`switch`, option equals current choice (`isCurrent`), a mutation `isPending`, or `syncRecoveryStatus` is `'syncing'`/`'sync_failed'` (`'unresolved'` unlocks normal actions). When switching within an already-enrolled offering, the client passes `existing_id`.
   - `EnrollmentList` totals **active** credits against `activeSemester.effective_credit_limit`, renders `/Lock.svg` with disabled actions on `cancelled`/`closed` rows, lets active rows focus `SectionPicker` (`onSelectOffering`), and confirms cancellation via Radix `AlertDialog`, passing `{ enrollmentId, offeringId }` to the mutation so the cancelled course's section cache refreshes even when another course is currently selected.

## 5. State Ownership, BFF Boundary & Client Recovery

### State Boundaries
- **TanStack Query** ([options.ts](../web/src/lib/query/options.ts), [keys.ts](../web/src/lib/query/keys.ts)): owns server state (`me`, `semesters`, `offerings`, `sections`, `enrollments/details`), wrapped in `Providers` ([providers.tsx](../web/src/app/providers.tsx)) which binds `onUnauthorized` to clear cache, reset store, and redirect to `/login`.
- **Zustand** ([registration-ui-store.ts](../web/src/stores/registration-ui-store.ts)): owns local UI state only (`selectedSemesterId`, `selectedOfferingId`, `selectedSectionId`, `selectedLabId`, `lastReceipt`, `lastError`, `syncRecoveryStatus`, `syncRecoveryMessage`, `lastUncertainRequestId`, `lastUncertainOfferingId`, `listsRefreshedAfterPoll`, `unresolvedRequest`).
- **URL Search Params**: owns `q` and `page` for sharable/reloadable catalog filtering.

### Period Window Auto-Unlock & `request_id` Recovery
- **Period boundary timer & clock sync (`useSemestersQuery`)**: Global queries use `staleTime: 10_000` and `refetchOnWindowFocus: false`, while `useSemestersQuery` sets `refetchOnWindowFocus: true`, syncs `serverClockOffsetMs` from HTTP `Date` headers in `createApiClient`, and schedules a `window.setTimeout` via `getNextSemesterTransitionDelayMs` (`PERIOD_BOUNDARY_BUFFER_MS = 150`, `CLOCK_SKEW_GRACE_MS = 5_000`, `CLOCK_SKEW_RETRY_MS = 1_000`) to automatically invalidate `queryKeys.semesters` when server time crosses `opens_at` or `closes_at` without requiring F5. Receipt/error codes `P1001` and `P1014` also trigger immediate semester invalidation.
- **No blind `synced` / configurable timeout-safe body reads**:
  - Client timeout defaults: `15s` reads/login (`readTimeoutMs`), `35s` registration/cancel mutations (`CLIENT_MUTATION_TIMEOUT_MS` / `NEXT_PUBLIC_MUTATION_TIMEOUT_MS`), matched downstream with `32s` Nginx `proxy_read_timeout`, `28s` BFF `BFF_MUTATION_TIMEOUT_MS`, `25s` Go `HTTP_WRITE_TIMEOUT`, and `23s` Go `REGISTRATION_WRITE_TIMEOUT`.
  - Strict schema checks (`isReceiptShape` checks `turn_no`, `accepted` boolean, `result_code`, `detail`, `enrollment_id`, `policy_code`; `isRequestStatusShape` validates status lookups).
  - `409 concurrency_conflict` (definitive `40001` PostgreSQL rollback response received by browser) surfaces the conflict message and invalidates lists cleanly (`isUncertainNetwork: false`), whereas aborted reads, truncated mutation JSON, `502`, and `504` enter `request_id` recovery (`isUncertainNetwork: true`).

```mermaid
sequenceDiagram
  participant UI as RegistrationWorkspace
  participant Client as "createApiClient (35s mut)"
  participant BFF as "Next.js BFF (28s mut)"
  participant GoPG as "Go 23s/25s + PG"

  UI->>Client: "requestSection / cancelEnrollment (retry: false, uuid request_id)"
  Client->>BFF: "POST + X-CSRF-Protection: 1 + HttpOnly cookie"
  BFF->>GoPG: "Forward Bearer + request_id"
  alt Connection drop, timeout, invalid mutation OK JSON, or 502/504
    Client-->>UI: "ApiClientError (isUncertainNetwork: true)"
    UI->>UI: "Lock write buttons (syncRecoveryStatus = syncing)"
    loop "Up to 6 polls [0,200,400,800,1500,2000]ms"
      UI->>BFF: "GET /api/v1/registrations/requests/{requestId}"
      BFF->>GoPG: "Query audit.client_request_outcomes"
    end
    UI->>BFF: "Refetch enrollmentDetails, offerings, sections"
    alt found = true and refetches succeed
      UI->>UI: "Apply receipt/error -> status = synced"
    else found = false after poll + list refetch
      UI->>UI: "status = sync_failed (Recheck or Stop Waiting AlertDialog -> unresolved)"
    end
  end
```

### BFF Security Guards
- **Cookies** ([cookie.ts](../web/src/lib/auth/cookie.ts)): validates 43-char base64url token format (`isValidSessionToken`); emits `Path=/; HttpOnly; SameSite=Lax`, naming `__Host-session` (`Secure`) by default or `cr_session` only when `AUTH_COOKIE_SECURE=false`.
- **CSRF** ([csrf.ts](../web/src/lib/auth/csrf.ts)): all mutations require `Sec-Fetch-Site === "same-origin"` (if header present), `X-CSRF-Protection: 1`, and an `Origin` or `Referer` matching `APP_ORIGIN` (or `X-Forwarded-Host`/`X-Forwarded-Proto` only when `BFF_TRUST_PROXY=true` and `APP_ORIGIN` is unset).
- **Allowlist & payload caps** ([bff-allowlist.ts](../web/src/lib/api/bff-allowlist.ts), [bff-proxy.ts](../web/src/lib/api/bff-proxy.ts)): permits only 9 student upstream routes (`me`, `semesters`, `semesters/:id/offerings`, `offerings/:id/sections`, `enrollments`, `enrollments/details`, `registrations`, `registrations/cancel`, `registrations/requests/:requestId`) with validated positive integers/UUIDs, `8192`-byte JSON cap (`413 payload_too_large`), `10s` login/read timeout, `28s` default mutation timeout (`BFF_MUTATION_TIMEOUT_MS`), wraps full `upstream.text()` body reading inside the same timeout/error `try/catch`, and clears the browser cookie on upstream `401`.

## 6. i18n & Frontend Verification

- **Locales**: Vietnamese default (`web/src/locales/vi/*.json`) paired 1:1 with English (`web/src/locales/en/*.json`) across `common`, `auth`, `registration`, and `errors` (`translateErrorCode` maps `P1xxx` including `P1024` and HTTP/BFF error codes with non-technical user-facing copy).
- **Automated test coverage** (`make web-check` & `make web-e2e`):
  - **Vitest / RTL** (5 files, 42 tests):
    - [bff.test.ts](../web/src/lib/__tests__/bff.test.ts): BFF allowlist, CSRF origin/proxy checks, cookie hardening, timeouts & mid-body `upstream.text()` stream/timeout errors, body limits, token redaction.
    - [properties.test.ts](../web/src/lib/__tests__/properties.test.ts): property-based tests (with `fast-check`) over allowlist path safety + request-status UUID pinning, `parsePositiveTimeoutMs` bounds, BFF mid-body `upstream.text()` failure mapping, cookie/state invariants, and `P1001`–`P1024` translations.
    - [i18n.test.ts](../web/src/lib/i18n/__tests__/i18n.test.ts): `vi`/`en` locale key parity and error code translations.
    - [properties.test.tsx](../web/src/features/__tests__/properties.test.tsx): enrollment credit sum/button state invariants, separation of `409 concurrency_conflict` from uncertain network, truncated/schema-invalid HTTP 200 JSON & HTTP `Date` offset sync, `getNextSemesterTransitionDelayMs` clock-skew bounds, consecutive multi-`unresolvedRequests` state-machine convergence, and per-offering cancel cache invalidation under `staleTime`.
    - [registration-flow.test.tsx](../web/src/features/__tests__/registration-flow.test.tsx): period auto-unlock timer (including client clock skew > 5s synced via `Date` header), `P1001`/`P1014` sync, truncated JSON/mid-body timeouts, receipt schema check, delayed `request_id` confirmation, manual recheck `requireConfirmation: true`, `"Dừng chờ xác nhận"` `AlertDialog` -> single & consecutive multi-request `unresolvedRequests` queue -> late confirmation, `page=2` preservation across search debounce, stale offering lock during debounce, `enrollmentsQuery.isPending` lock, cancel cache invalidation, and search selection reset.
  - **Playwright E2E** ([registration.spec.ts](../web/e2e/registration.spec.ts), 8 specs against isolated `E2E_DB`): login/reload/logout session persistence (`HttpOnly`, empty Web Storage), concurrent dual-browser race for last seat, lab switch preserving active enrollment on rejection, MATH101 register + cancel roundtrip, network abort recovery without POST retry, timer-driven window unlock without F5, delayed `request_id` recovery confirmation, and manual recheck + `"Dừng chờ xác nhận"` `AlertDialog` -> `unresolved` -> late confirm flow.
