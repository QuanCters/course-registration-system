---
name: decision-gate
description: Decide big choices without babysitting. Use when choosing a design, runtime, model, or library, or fixing a platform bug with several fixes. Skip for small changes.
---

# Decision gate

The agent decides by default.

## Steps

1. **Research.** Use `../code-literature-review/SKILL.md`. Spike the top 2 or 3 options in a scratch worktree, never the task branch.
2. **Cheap fix first.** If a cheap, easy-to-undo workaround exists, apply it now. Rewrite only if it is not enough.
3. **Decide.** If one option is clearly better, choose it and report `Decision: <choice> because <evidence>`. Do not ask.
4. **Gate.** Stop and ask only when all three hold:
   - Hard to reverse or costly if wrong (runtime, model, data format, architecture).
   - Options differ in outcome, not just as variants of one approach.
   - Research and spikes still leave the evidence insufficient.

   Otherwise pick the best-supported option, log the `Decision:` line, continue.
5. **Ask once.** At most 1 stop per task. Batch every question into it and keep doing independent work. Give at most 3 options, each with spike result, long-term cost, and risk, then a recommendation.

## Optimization runs

Quantization, benchmarks, tuning, perf sweeps: do not ask first. Run to completion, report before and after numbers under the same conditions, and let the user pick. Never overwrite the original model, config, or data; write results elsewhere. Respect the user's time or cost limit, or state the limit used. If the run costs real money or changes data that cannot be restored, the Gate applies.

## Report

One `Decision:` line per choice, plus the question if the Gate fired. Changing existing user-visible behavior or API contracts requires user approval first.
