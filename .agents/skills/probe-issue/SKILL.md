---
name: probe-issue
description: Run the changed artifact for real, compare it with a baseline, and find anything abnormal in speed, memory, correctness, reliability, security, UI, cost, or compatibility. Use before merge for a change to something that runs, or when something "feels wrong".
---

# Probe issue

Passing tests do not rule out slow starts, leaks, broken old inputs, or a wrong look. Run it and look.

## Terms

- **Artifact**: the thing the user runs or reads, such as an app, service, CLI, model, library, or document.
- **Baseline**: the base branch or last known good artifact when executable; otherwise the written spec or user limits, and with neither, measured values marked `n/a: no baseline`.
- **Probe**: one controlled run that observes one property of the artifact.
- **Anomaly**: a probe result outside the tolerance in the table, a new error or warning, or a visible difference from the baseline that the change did not intend.

## Steps

1. **Fix the artifact and the baseline.** Exercise the artifact and any executable reference as the user does, with the same inputs and settings. Keep the host the same, except for Compatibility. Changes affecting nothing users run or read need no probe; say why. Done when available artifacts can be exercised.
2. **Pick probes.** List only affected areas before running. Done when listed.
3. **Run each probe** on the changed artifact and any executable reference, once each, and 3 times only for a numeric property that matters to the change. Record results in a table. Done when probes have results.
4. **Judge.** Compare executable references using the tolerance column; apply written specs directly and prefer user limits when present. Without a comparison, mark it unavailable; report measurements and absolute failures, including crashes, hangs, corruption, and steady growth. Done when probes have verdicts.
5. **Hand off each anomaly** to the skill in the last column. Probe again after the fix. Done when each anomaly is fixed and probes clean, or is reported. An anomaly the change intends, or that cannot be fixed, goes in the report and is never hidden.
6. **Report** with a table: probe, baseline, changed, verdict, and what was done.

## Probes

| Area | Probe | Tolerance | Hand off to |
|---|---|---|---|
| Speed | Start-up and idle time where they exist, and the latency or throughput of the main operation | Over 10% slower | **optimize-performance** |
| Build time | Cold and warm build time | Over 10% slower | **optimize-performance** |
| API slower than baseline | p50 and p95 of correct responses | Over 10% slower | **optimize-performance** |
| Memory and resources | Peak and steady memory, CPU, disk, and open files over repeated runs | Over 10% more, or any steady growth | **optimize-performance** |
| Correctness | Outputs on frozen inputs, edge inputs, empty and very large input | Any difference not intended | `diagnosing-bugs` if installed |
| Reliability | Restart, kill mid-run, repeat, run two at once, lose a dependency | Any crash, hang, or corrupt data | `diagnosing-bugs` if installed, plus **implicit-state** when the failure depends on order, timing, or environment |
| Cost | Calls, tokens, compute time, or storage per run | Over 10% more | **optimize-performance** |
| Security | Access, secrets in output or logs, untrusted input | Any new exposure | **security-check** |
| Compatibility | Other OS, version, or configuration that is supported | Any new failure | `diagnosing-bugs` if installed, then integration checks on the other target |

To add an area, add a row.

## Required probes

Each change type has required probes, and a slow or odd result met while working is an anomaly: read [required.md](required.md).
