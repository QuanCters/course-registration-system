# Areas

Find the area and read its row. A user's target replaces any reference.

| Area | Measure | Tool | Reference target | Hand-off |
|---|---|---|---|---|
| Backend | p50, p95, p99, throughput, N+1 queries | Load generator, query log, profiler (`pprof`) | User's SLO, else probe flags over 10% worse than baseline; tuning uses the stricter acceptance rule | Time and space complexity row |
| Time and space complexity | n, 2n, 4n, 8n; log-log slope versus expected big-O | Go benchmarks (`go test -bench`), memory profiler | Expected order | Code owner |
| Build and CI | Cold and warm build time, cache hit rate, runner minutes | Build timings, CI logs | No more than 10% slower than baseline | Code owner |
| Memory | Peak and steady memory across runs, allocations, goroutine leaks | `go test -benchmem`, heap profiler (`pprof`) | No steady growth; no more than 10% above baseline | Code owner |
| Cost | Calls, compute time, storage per run | Provider usage logs, counters | At most baseline or user's budget; ask if unknown | Code owner |
