---
name: implicit-state
description: Find and fix implicit machine state in code under review, where behavior depends on something the code does not name or pass in. Use when reviewing a change before merge, and when a bug depends on order, timing, environment, or leftover data.
---

# Implicit state

**Implicit machine state** is anything that changes what the code does but is not a parameter, a field of a named type, or a stored value the reader can see at the call site. The same inputs then give different results on another machine, another run, or another order of calls.

## Where it hides

| Kind | Examples |
|---|---|
| Process | Global or module variables, singletons, caches, memoized results, registered handlers |
| Environment | Environment variables, current directory, locale, timezone, `PATH`, installed tool versions |
| Time and chance | Wall clock, monotonic clock, random values, generated ids, retry timers |
| Disk and network | Leftover files, lock files, temp paths, config read at import, ports, DNS, a service that is "already running" |
| Encoded in flags | Several booleans or nullable fields whose combinations mean a mode, "initialized" or "loaded" flags, a status string compared in many places |
| Order | A call that only works after another call, a field set in one function and read in another |
| Concurrency | State shared by threads, tasks, processes, or worktrees, such as the git stash or a lock directory |

## Steps

1. **List the reads.** For each changed function, list everything it reads or writes that is not in its signature. Done when every changed function has a list, or `none`.
2. **Judge each item.** Keep it only if it is real configuration or a real boundary, such as the clock at the edge of the program. Mark it a **finding** when a hidden value changes the result, when two items must agree, when order matters, or when a test needs setup that the code never states.
3. **Fix at the cause.** Pick the smallest fix that makes the state visible:
   - Pass the value in as a parameter, and read the environment or clock once at the edge.
   - Replace boolean combinations with one named type, such as an enum or state machine, so illegal combinations cannot exist.
   - Make a step safe to run twice and in any order, or make the order a type: a function returns the value the next one needs.
   - Give shared state one owner, or stop sharing it.
   - Remove a cache or global that only hides a slow call.
   A guard, retry, or wait that covers the state is not a fix. If it is the only option, get a read-only second opinion or user approval first.
4. **Prove it.** Run the changed code with the hidden state set differently: another directory, an empty environment, a fresh machine state, reversed call order, a fixed clock. Use the `probe-issue` skill or an isolated integration run for verification. Done when the result no longer depends on the state you made explicit.
5. **Report.** For each finding, give the state, the place, the failure it could cause, the fix, and the check that proved it. Write `none found` for each changed function with no finding.

Apply this to changed code only. A finding in untouched code goes in the report, not in the diff, unless the change depends on it.
