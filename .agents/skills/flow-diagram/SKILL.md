---
name: flow-diagram
description: Draw the flow of a code, architecture, or process change as a mermaid diagram derived from the code, with failure paths. Use for a code, architecture, or flow change, such as a login with 2FA or an inference pipeline.
---

# Flow diagram

A diagram is evidence only when it comes from the code and shows every exit. Output a mermaid block, which GitHub renders.

## Pick the diagram by the question

| Question | Diagram |
|---|---|
| Who talks to whom over time (login, 2FA, API calls) | Sequence |
| States and transitions (session, order, job) | State machine |
| How data moves end to end (inference: input, preprocess, model, postprocess, output, plus cache, batch, fallback) | Pipeline DAG or data flow |
| Who owns each step | Swimlane (flowchart with subgraphs) |
| System boundaries | C4 context or container |
| Decisions and branches | Flowchart |

## Steps

1. **Name the actors** and the start and end states.
2. **Draw the happy path** unbroken from start to success.
3. **Add every failure path**: denied, expired, wrong code, timeout, retry, rate limit, partial failure, cancel. Each branch ends in an end state.
4. **Map nodes to code.** Read the code first, never draw from memory. Add a legend naming the file or function of each node.
5. **Check it.** No dead ends, and it renders (mmdc or GitHub preview).
6. **Place it** in the PR body. If a diagram for this area already exists (for example under `docs/`), update and link it instead.

The grader gets the diagram and checks it against the code.

## Output

One mermaid block, the legend, and the question it answers in one line.
