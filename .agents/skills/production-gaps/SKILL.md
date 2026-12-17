---
name: production-gaps
description: Find production failure gaps before planning a code change. Use at the start of a task that changes code, and when the design touches data, concurrency, access, cost, or rollout.
---

# Production gaps

Read the request, domain docs, and existing code first. State the user outcome, constraints, and assumptions.

## Gaps

Trace the user flow through the relevant failures in access, privacy, data integrity, timeouts, retries, duplicate or concurrent actions, partial failure, load, cost, dependencies, observability, migration, rollout, rollback, and recovery. For each material gap, give a failure scenario, user impact, proposed safeguard, and acceptance check. Separate required safeguards from optional or deferred work. For docs and mechanical edits, mark `n/a: <reason>`.

## References

For unfamiliar capabilities and consequential designs the repo does not already address, use the `code-literature-review` skill.

## Scope

Sort each finding into Do, Ask, and Note as the `foresee` skill describes. Treat inferred requirements as assumptions and keep speculative features out of scope.

The plan is ready when each material gap has a safeguard or an explicit unresolved decision. Carry the safeguards and acceptance checks into review and the `probe-issue` skill.
