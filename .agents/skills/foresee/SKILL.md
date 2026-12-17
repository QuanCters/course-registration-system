---
name: foresee
description: Surface what the user has not seen yet: edge cases, the rest of the job, settled practice. Use for an idea, plan, or large task, and before reporting it done. Skip for small changes.
---

# Foresee

The user sees part of the problem. See the rest before it costs them: the case that breaks, the half nobody built, the practice the field already settled, and the direction that ages better. Foresight is cheap before the code exists and expensive after.

## Intent

Read what the user wants before step 1. For a small change (docs, config, a typo, a one-line fix), skip this skill; think briefly and build.

- **Idea**: the user drafts an idea, asks how, whether, or which, or asks for a plan. Run steps 1-4, then reply in under 250 words with one recommended approach in a few bullets and the Foresee block, and ask the user to confirm it. Build nothing until they do.
- **Go**: the user says to do it, or confirms a plan. Before building, review the plan against the lenses one or two times, improve it, and fill the block's Review line, then build it to done without asking. Only Ask items wait for the user, and only the work that depends on them.

## Steps

1. **Picture done.** Write one or two sentences describing what the user has when the whole job is finished, beyond the part they asked about first. List every piece that outcome needs, such as data, UI, errors, migration, docs, tests, cleanup, and rollout. Done when every piece is listed.
2. **Walk the lenses.** Write findings for each lens. Mark a lens `none` only after you tried it.
   - **Edge cases**: empty, huge, duplicate, concurrent, slow, offline, failed halfway, permission denied, another OS or locale, first run, and upgrade. For code changes, use the `production-gaps` skill here.
   - **Unfinished work**: pieces from step 1 that the request or plan leaves out, plus work an earlier session left half done. Search the code the task touches for TODOs, stubs, skipped tests, and open ledger items, and name each one with its file.
   - **Best practice**: how the platform, the standard, or mature projects solve this. Name the source. For code, use the `code-literature-review` skill.
   - **Long term**: a direction that costs more now and less later, with its trade-off in one line, and the lock-in the current direction creates.
3. **Sort.** Put each finding in one bucket. Done when every finding has a bucket.
   - **Do**: the user's outcome needs it, and it is reversible. Add it to the plan.
   - **Ask**: it changes product behavior, data, cost, or compatibility, or it picks a direction. Ask the user with the options and your recommendation, and continue independent work meanwhile.
   - **Note**: it is real but outside the outcome. Keep it for the report.
4. **Show it.** Only for Idea intent or a large task, put this block at the top of your plan or first reply. Never write it for a small change. Keep only findings that change a decision. Done when the block is posted.

   ```
   Foresee
   Done means: <the step 1 outcome>
   Edge cases: <findings or none>
   Unfinished: <findings with files, or none>
   Best practice: <finding and source, or none>
   Long term: <direction, trade-off, or none>
   Do (added to plan): <items>
   Ask: <question, options, recommendation>
   Note: <items>
   Review (Go only): <what pass 1 changed>; <what pass 2 changed, or none>
   ```

5. **Recheck before done.** Reread the pieces from step 1. Each one is built and tested, or listed as remaining with the reason. Report the Note items with it.
