---
name: code-literature-review
description: Before building, study how existing projects and frameworks solve the same problem, pick the approach that ages best, and adapt it to this project. Use when choosing a design, library, or method, and when the work is something other projects already do.
---

# Code literature review

The best approach is not always a library. It is the one that costs least over the long run for this project. Read how others did it, then adapt. Do not copy.

## Terms

- **Source of truth**: code at a pinned commit. Docs, DeepWiki, and blog posts are leads and must be checked against the code before they count as evidence. For the no-library approach, the standard library source or its official docs, and this repo's code, count as evidence.
- **Question**: the one decision the review informs, written in a sentence.

## Steps

1. **Write the question.** State the decision, this project's constraints, and the approach you would take without research. Done when all three are written.
2. **Pick 3 to 5 candidates**, including the approach with no library. Favor maintained projects that solve the same class of problem with documented production use. Done when each candidate is listed with the reason it was chosen. Find them with `gh search repos '<topic>' --language <lang> --sort stars --limit 10`, DeepWiki, or what you already know. If fewer than 3 real projects exist, list the ones that do and say so. Do not pad with variants of one approach. If the search returns nothing, drop `--language`, use broader or alternative topic words, or ask DeepWiki which projects solve it.
3. **Collect evidence by cost, cheapest first.** Move to the next level only when the cheaper one cannot answer. Search in a scratch folder, not in this repo.

   | Level | Use for | How | Trust |
   |---|---|---|---|
   | 0 | This repo and installed dependencies | `grep` | Source of truth |
   | 1 | Orientation: which modules and files matter | DeepWiki `ask_wiki_question` or `read_wiki_structure`, both with `repoName` (`owner/repo`) and, for the first, `question`. Ask for file paths, one question per project | A lead only, it can be outdated |
   | 2 | One or two files, one symbol | `gh search code '<symbol>' --repo <owner>/<repo>` to find the path (default branch only), then resolve the SHA with `gh api repos/<owner>/<repo>/commits/HEAD --jq .sha` and read the file with `gh api repos/<owner>/<repo>/contents/<path>?ref=<sha> -H "Accept: application/vnd.github.raw"` | Source of truth |
   | 3 | Many files, tests, history, or a benchmark | `git clone --quiet --depth 1 --filter=blob:none --sparse <url> <clone>`, then `git -C <clone> sparse-checkout set <path>`. For one file's history use `gh api repos/<owner>/<repo>/commits?path=<file>`. Use `git log -S` only in a clone without `--depth` | Source of truth |

   Read only. Do not run install scripts or untrusted code outside a sandbox. Done when each project candidate has code evidence at a commit SHA, and the no-library approach has stdlib source or docs and this repo's code.
4. **Extract the approach, not the code.** Fill one row per candidate: approach, evidence (`file:line @sha`, or stdlib and repo code for the no-library approach), the alternatives it rejected, strengths, long-term cost (upgrades, scale, lock-in, maintenance), fit with this project. Include incidents and open issues you found. Mark facts you could not find `unknown`, and say how you tried. A candidate with no code evidence stays `unknown` and cannot be chosen, so read its code or drop it. The no-library approach is exempt: its evidence is the standard library source or docs and this repo's code. Stars and company success do not prove code quality. Done when the table has no empty cell.
5. **Decide.** Pick the smallest adaptation that fits this project and ages best. Check the license before reusing code. Stop when the decision has enough evidence. If research was skipped or inconclusive, say why and how to verify the local design. Source and date any claim about longevity, users, or revenue. Never invent evidence. Done when the choice and the rejected options, each with a reason, are written.
6. **Report weaknesses you found.** If a reference project is slow, wasteful, or unsafe in a way you can show with evidence, tell the user. Do not fix it upstream. Hand it to `optimize-performance` when this project would inherit it.

## Save tokens

- Ask DeepWiki first for the map, then read only the files it names, at line ranges.
- Prefer one raw file over a clone. Prefer a sparse shallow clone over a full one.
- For deep reading, use a research subagent with a word limit and ask for the table only.
- Save findings to a notes file with the SHA and date, so another agent does not repeat the search.

## Report

One table from step 4, the decision, and the weaknesses found, in at most 250 words.
