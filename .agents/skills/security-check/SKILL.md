---
name: security-check
description: Check a change for security flaws by attacking it in the user's own test environment. Use when a change touches auth, permissions, external input, secrets, dependencies, CI, or agents.
---

# Security check

Output: a table of area, status, evidence, severity. Areas live in `areas.md`.

## Steps

1. **Threat model.** List assets, entry points, and trust boundaries the change touches. For each boundary ask the STRIDE questions: spoofing, tampering, repudiation, information disclosure, denial of service, elevation of privilege. Done when each boundary has an answer or `n/a`.
2. **Pick areas.** Check only the areas in `areas.md` the change touches. Mark the rest `n/a: <reason>`. Done when every area has a status.
3. **Prove it.** For each touched area, attempt a real attack in the user's own test environment, never against outside systems or real data. For a fix or a newly introduced flaw, show the attack succeeds on the flawed version and fails after the fix. When no exploit is found, use a known vulnerable fixture or other positive control to show the check can fail. Done when each touched area has attack evidence or an explicit unverified reason.
4. **Ask.** If compliance duties or the risk budget are unclear, ask the user if interactive; otherwise write the assumed duties in the PR Caveats and continue. Done when answered or the assumption is written.
5. **Rate.** Classify each finding as `blocker` or `nit`: an exploitable flaw, exposed secret or data, or a touched area without attack evidence is a `blocker`; defense-in-depth improvements without an active exploit path are `nit`. Done when every finding has a severity.
