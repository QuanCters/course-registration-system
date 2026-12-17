---
name: blast-radius
description: Use for "blast radius of X", "what could this break", or a small diff you do not trust. Finds what a change could break outside the diff and proves the one fact it is safe because of.
---

Ported from pstack.

# Blast radius

Find what a change breaks somewhere else, before it ships. Listing callers is not the job, because grep does that. The job is the breakage grep does not show. `how` says what the code does and `why` says why it has that shape.

Do not trust your own writeup. It reads as convincing whether or not it is true, so find the one or two facts the safety depends on and prove them by running code. For each fact, get it as far down this ladder as is cheap, and say where it stopped.

1. You said so. Worthless alone.
2. You pointed at the line: a real `file:line`, or the library's own source.
3. You walked the failure step by step and it does not reach.
4. You ran a script or test that calls the real code and fails loud if you are wrong. Usually one small script that imports the library the app ships and calls the function you worry about.
5. You reproduced it in the running app.

## Steps

1. **Read the change.** The diff, the symbols it adds, changes and deletes, and what it now does differently, including the part the diff does not spell out. Done when you can state that in one paragraph.
2. **Find the one fact it is safe because of.** Most risky-looking changes are safe because of one fact, such as "this call only drops already-dead cache entries". If it holds, most risky cases clear at once. Spend your time here, not on a list of maybes. Done when one fact is written down.
3. **Look where grep stops.** Read the source and pinned version of any library you call. Work out when things run. Follow what a symbol search misses: a returned JSON, a DB column, a wire format, another language reading the same bytes, a feature flag, code three hops downstream. For order, timing, or environment, use `../implicit-state/SKILL.md`. Done when each place is checked or marked skipped.
4. **Rate each risk.** Give a real chance and a real cost. Cite a real `file:line`, and paste the proof for risks that matter. A search that finds nothing is still an answer. Never make up a caller or an API. List cleared risks separately. Done when each risk has a chance, a cost and a citation.
5. **Prove the one fact.** Write a script or test that runs the real code, run it, and paste what happened. For a whole-artifact comparison, use `../probe-issue/SKILL.md`. Done when the output is pasted, or the fact is marked unproven with the exact test to run. When you may not build, edit or run code, also say which ladder rung you reached.
6. **Big or wide change.** Ask separate subagents the same question and merge the answers.

## Output

- **What it does.** What changed, including the non-obvious part.
- **The one fact it is safe because of.** The fact, the ladder step reached, and the proof, or "unproven".
- **Risks.** How it breaks, `file:line`, likelihood and cost, how to check.
- **Cleared.** What you checked and why it is fine.
- **Before you merge.** The cheapest test that catches the real bug, including your script.

Strip anything private before sharing externally.
