---
name: diagnosing-bugs
description: Diagnosis loop for hard bugs and performance regressions. Use when the user says "diagnose" or "debug this", or reports something broken, throwing, failing, or slow.
---

# Diagnosing bugs

Adapted from Matt Pocock's `diagnosing-bugs` (MIT license). A discipline for hard bugs. Read `GLOSSARY.md` and the ADRs of the area first, if they exist.

**Redact** every secret in commands, outputs, and captured artifacts: write `<REDACTED>`, keep credentials in env vars, and quote only the lines that carry the signal.

## 1. Build a feedback loop

This is the skill. A tight pass/fail signal that goes red on this bug finds the cause; without one, reading code will not. Try, in order:

1. A failing test at the seam that reaches the bug.
2. A curl or HTTP script against a dev server.
3. A CLI run on a fixture, diffed against a known-good output.
4. A query or trace inspection against database state, logs, or metrics.
5. A replay of a captured trace, request, or event log.
6. A throwaway harness with a minimal slice of the system.
7. A fuzz loop, for "sometimes wrong output".
8. A bisection harness (`git bisect run`) when the bug appeared between two states.
9. A differential run of old against new, or two configs.
10. Last resort: a script that drives a human through the steps and captures the output.

Then tighten it: faster, a sharper assertion, more deterministic (pin time, seed random, freeze network). For a flaky bug, raise the reproduction rate (loop 100 times, add stress, narrow timing) until it is debuggable.

If you cannot build a loop, stop. List what you tried and ask for an environment that reproduces it, a redacted artifact (HAR, log, core dump), or permission to add temporary instrumentation. Do not hypothesise without a loop.

**Done when** one command, already run once with its output shown, is red-capable (asserts the user's exact symptom), deterministic, fast (seconds), and runs unattended (a human-driven script counts). No such command, no phase 2.

## 2. Reproduce and minimise

Run it several times and watch it go red each time. Check it shows the user's failure, not a nearby one. Then remove inputs, callers, config, data, and steps one at a time, re-running after each cut. Done when every remaining element is load-bearing: removing any one turns it green.

## 3. Hypothesise

Write 3 to 5 ranked, falsifiable hypotheses before testing any: "If X is the cause, changing Y makes the bug disappear." A hypothesis with no prediction is a guess; sharpen or drop it. Show the list to the user before testing, but do not wait for a reply.

## 4. Instrument

Each probe maps to one prediction; change one variable at a time. Prefer a debugger over logs, and targeted logs over "log everything". Tag every debug log with a unique prefix such as `[DEBUG-a4f2]`. For a performance bug, measure a baseline first, then bisect.

## 5. Fix with a regression test

If a seam exists where the test hits the real bug pattern, turn the minimised repro into a failing test there, watch it fail, fix, watch it pass, then re-run the phase 1 loop on the original scenario. If you forced the red by editing code or a fixture, diff against a pristine copy to prove the edit landed. If no correct seam exists, that is a finding: say the architecture prevents locking the bug down.

## 6. Clean up

Done when the original repro no longer reproduces, the regression test passes (or the missing seam is noted), every debug tag is gone (`grep` the prefix), throwaway prototypes are deleted, and the PR or commit names the hypothesis that proved right.
