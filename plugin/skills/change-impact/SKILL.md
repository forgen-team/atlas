---
name: change-impact
description: Finds what a code change breaks or leaves behind — the exact line, how its behaviour changes, what to do — in this repository and in the other repositories atlas has indexed. Use after changing code, before a commit or a pull request, when reviewing a diff or a PR, or when asked what a change affects ("what does this break", "impact of this change", "변경 영향 봐줘", "이거 고치면 어디가 영향받아").
argument-hint: "[base branch, commit, or PR number]"
allowed-tools: Read, Grep, Glob, Bash(git diff:*), Bash(git status:*), Bash(git log:*), Bash(git show:*), Bash(git merge-base:*), Bash(git rev-parse:*), Bash(gh pr diff:*), Bash(gh pr view:*), mcp__plugin_atlas_atlas__other_repos, mcp__plugin_atlas_atlas__search_code, mcp__plugin_atlas_atlas__read_code
---

Find where this change breaks something or makes behaviour go out of step, and what should have been changed with it and was missed — in every repository you can read here, not only the changed one. Leave out the style of the changed lines and general advice. Write only what you confirmed by reading the code yourself.

The change is what the argument names: a PR number (`gh pr diff`), or a branch or commit to compare with (`git diff $(git merge-base <base> HEAD)`). With no argument it is the uncommitted change (`git diff HEAD` and the new files in `git status`), or, when there is none, this branch against the default branch.

Right after reading the change, call `other_repos` — every time, also when the change looks local — with the changed files and lines (`path:12-40`) and `repo` set to the absolute folder of this repository (`git rev-parse --show-toplevel`). It returns the code in repositories you do not have open that is tied to the change by requests, tables and packages. For every link that touches what changed, open the code with `read_code` and compare the two sides: names, required and allowed values, status and error codes. When the change adds, renames or removes an error code, field, route, column or enum value, run `search_code` for the place on the other side that handles it. If these tools are missing or fail, say so in one line.

Answer in the language the person writes in. At most 6 items, most important first. Each one:

**1. <what goes wrong, in words a colleague outside this code understands>**
- Where: `repo/path:line`
- Before → after: how it behaves now and how that becomes different or out of step after this change, in one or two sentences with the concrete condition and values
- Do: one sentence
- Sure: confirmed | likely

If there is no problem, say so. End with one line: the repositories you looked at, and for the ones read through atlas the indexed commit (`indexedSources`), since the code there may be newer.
