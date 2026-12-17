# Required probes and anomalies

## Required by change type

Pick the row for the change. Run its probes even when the goal did not name them. Compare baseline and changed values when modifying an existing feature; for a new feature, check against the spec or target limits.

| Change | Required probes |
|---|---|
| New or changed API endpoint | Basic load test: fixed concurrency and duration, throughput, p50, p95, p99, error rate; one run with a bad input. Compare with the baseline when the endpoint already exists. |
| Code on a hot path, parser, or data job | Go benchmark (`go test -bench=. -benchmem`) on a frozen input, plus peak memory |
| Database query or migration | Time on a realistic data size, and the migration's duration and lock behavior |
| Build, CI, or install | Cold and warm time |

## Abnormal while working

Any run, test, or build that takes visibly longer than the baseline or than earlier runs of the same work is an anomaly, even when no probe above listed it. Stop and record the numbers. Hand a slow or heavy result to **optimize-performance** and a wrong or unstable one to a fresh review or `diagnosing-bugs` subagent. Address the anomaly or record it in the final notes before wrapping up.
