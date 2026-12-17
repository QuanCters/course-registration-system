# Optimize performance: terms and report

## Terms

- **Correctness gate**: the check that the results stay the same. It is exact equality, or a tolerance the user stated. Define it before the first change. With no tests, save the baseline outputs on the frozen inputs and diff against them. Normalize documented noise such as timestamps, or ask the user.
- **Step**: one stage of the end-to-end path, such as load, parse, compute, write, or one request type.
- **Spread**: the largest minus the smallest baseline run.
- **Dimension**: what you measure and optimize, such as time, memory, or cost.
- **Stop point** for a step: no untried idea remains, 3 changes in a row failed the keep rule or were reverted, or the next idea is both **complex** and **small**. Complex means a new dependency, an architecture change, unsafe code, or a clear loss of readability. Small means the next idea is expected to save less than 5% of the end-to-end metric. A user's own limits replace these defaults.

## Comparison and acceptance

Record the average where applicable, alongside the median and tails. Compute each variant’s latency tails from individual observations using the same workload and sampling method. If either variant has fewer than 20 observations, compare both maxima and label them as maxima; otherwise compare p95 and p99. For runtime selection, tuning, and claim checks, compare at least 5 interleaved runs each of the reference and candidate on the same inputs, resource limits, and host. Confirm each ran; for claim checks, use existing artifacts or isolated scratch builds and do not change the candidate or runtime in use. Report whether the gate, gain, guards, and tails pass without changing either version. Accept a candidate only if the correctness gate passes, the median improvement in the primary metric beats baseline spread, all guard limits pass, and the applicable latency tail comparison does not worsen. Mark inapplicable tails `n/a: <reason>`. Try cheap and simple ideas first. Record why each rejected change failed.

## Target check

After profiling the gate-passing original baseline, after runtime selection, and immediately after each accepted change, check the user's target. If met, exit optimization and proceed to final measurement and report; never stop on a rejected candidate. Preserve the user's metric, direction, comparator, and original reference for relative targets. With no target, continue until all steps stop.

## Profiling

Before runtime selection, measure each original step with a profiler, timers, or metric-appropriate instrumentation; write a table of each step and its measured primary metric. For additive metrics, include each step’s share of the measured end-to-end total; omit shares for non-additive metrics. For non-additive metrics, measure each step’s effect on the end-to-end metric, such as with a trace or controlled single-step comparison on the frozen workload, and rank by that effect. If attribution cannot be isolated, record it as unmeasured and do not rank it as proven. Profiling is done when the table is written. Reprofile the selected runtime if it changes.

## Runtime check (after original profiling, before tuning)

Compare each candidate runtime, engine, model, or setting against the same current baseline on the frozen workload using the acceptance rule. Select the best passing candidate by the primary metric and direction; retain the baseline if none passes. Record the choice and measurements.

## Baselines

Keep the original baseline profile, measurements, and outputs for the final before-and-after report and correctness gate. Resolve relative guard limits against the original baseline at freeze and keep those thresholds fixed. After selecting a runtime or keeping a change, compare subsequent candidates against that last accepted version. Keep the original inputs, output tolerance, and guard limits frozen to prevent drift.

## Changes that would alter results

A change inside the correctness gate is allowed, including lower precision when the user's tolerance covers it. If a gain needs a result change outside the gate (lower precision beyond it, a dropped input, a looser check, a different output order), do not apply it. Report the gain, the exact difference in results, and how to apply it. Never hide a correctness cost in an aggregate number.

## Report

Use tables: per dimension and per step before and after, kept changes with their gain, rejected ideas with the reason, and any result-changing option. End with a `Caveats` line: what was not measured or not optimized, such as other hardware or workloads. Never claim a gain for all inputs from one run or from an average.
