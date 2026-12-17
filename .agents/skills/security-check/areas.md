# Areas

| Area | Check |
|---|---|
| Authn and authz | Login, sessions, JWT/tokens, roles, object-level access (for example one student reading or dropping another student's enrollment). ASVS, OWASP Top 10. |
| Input and injection | Every external input reaching SQL queries, paths, templates, or external calls. Test malformed DTOs and hostile payloads. |
| Secrets | Keys, tokens, passwords in code, history, logs, or config. Run `gitleaks` (install if missing). |
| Supply chain | New or updated Go dependencies and build inputs. Run `govulncheck ./...` or OSV scanner (`go.mod`, `go.sum` pins). |
| Infra and CI | Workflow token permissions least-privilege, actions pinned by SHA, untrusted PR input not run with secrets. |
| Data and privacy | Student/personal data collected, stored, logged, or returned. Check minimal exposure, error sanitization, and retention. |
| HTTP API hardening | Trusted proxies (`SetTrustedProxies`), CORS origins, rate limits, request body size caps, and security headers. |
