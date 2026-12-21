# atlas MCP server (`atlas mcp`)

[한국어](MCP.ko.md)

Local to this Mac, stdio, read-only. Setup: [README](../README.md#use-from-claude-code).

## Common behavior

- Every tool takes `workspace` (name or id) and `limit` (top N per list, default 10, at most 50).
  The workspace is chosen from the argument, then `atlas mcp --workspace` (or `ATLAS_MCP_WORKSPACE`), then the only one if there is just one. If none can be chosen, the tool returns an error listing the names that exist.
- Answers: the first line is a summary, the second line is one JSON object. Lists are `{"total": all, "items": [top N]}`.
  If the JSON grows past 24 KB, N is halved and the answer rebuilt.
- JSON head: `workspace`, `notes` (warnings such as a stale code index, files that were not found, start points chosen by inference), `indexedSources`.
- `indexedSources` (left out when the workspace has no code snapshot): one entry per code source, sorted by name, for the latest finished snapshot — the one code, API and table results are read from. It is read again on every answer, so a collection the atlas app finishes while the server runs shows up at once. Compare `commit` with your own checkout to tell whether the index is behind.

  | field | meaning |
  |---|---|
  | `source` | source (repository) name |
  | `commit` | the commit the snapshot pinned (full SHA) |
  | `committedAt` | that commit's committer date (RFC 3339); left out when it was not recorded |
  | `snapshotAt` | when atlas pinned the commit |
  | `indexedAt` | when the code index (extract) of that snapshot finished with this atlas's extract version. Left out: not indexed yet, or indexed by another atlas version — code, API and table results then leave this source out |

  Document sources (Confluence, Jira, …) have no commit and are not listed. If the list cannot be read, the answer still comes back and `notes` says so.
- Location notation: code `repo:path[:line]`, symbol `repo:path#symbol`, evidence `repo/path:start-end @commit`.
- Evidence grades: `code` confirmed by code · `doc` backed by documents · `inferred` inferred · `unknown` no evidence.
- Bad input (an empty question, a card id that does not exist, ...) is returned as an `isError` tool error with the reason, not as a protocol error.

## Tools

### `find_code` — find code

| Input | |
| --- | --- |
| `query` (required) | part of a file path, a function or class name, an API path, a DB table name, or a business word |
| `kinds` | any of `file`, `symbol`, `api`, `table`, `area` (all when empty) |

Business words are widened to code names with the same expansion that Ask uses (`internal/terms`): term cards, explanations found in documents and tickets ("return (returnItem)"),
the built-in dictionary (for example the Korean word for refund, `환불` → `refund`), and identifier spellings (`cancelOrder` ↔ `cancel_order` ↔ `cancel-order`). At most 16 words, picked round-robin per word.
Output: `terms`, `files[{file, test}]` (implementation files first), `symbols[{name, kind, location, lines}]`,
`apis[{route, kind: server|client, handler, file, callers}]`, `tables[{name, file, users}]`,
`areas[{name, confirmed, matched: area|component, components[{name, paths}]}]`.

### `impact` — impact scope

| Input | |
| --- | --- |
| `files` | `path`, `repo:path`, `path#symbol`. The tail of a path (`payment/service.ts`) or an absolute path is also looked up in the latest snapshot (at most 3 when the tail is ambiguous) |
| `task` | a sentence about what you want to do. When `files` is empty, start points are chosen with the rules below (no AI); `notes` says they are inferred |
| `depth` | steps to follow backwards (default 2, at most 6) |

Start points for `task` (`internal/flow` `Seeds`; the same data and the same sentence give the same result):

1. Sentence to words: widened to code names with the same expansion as Ask (term cards, dictionary, identifier spellings).
2. Candidates are collected per kind: APIs (server route paths and handler names), tables (table names; column names only add to the score), services and shared libraries (function, method and class names, and rule constants named in `SCREAMING_SNAKE_CASE`),
   code files of the Ask evidence pack (content matches, at most 5; data files such as JSON/YAML and seed, fixture or translation folders are left out), and the code that policy cards matching the sentence point to (cards first, at most 2).
   Task-kind words such as "change", "update", "rule", "condition", "handle", "check", and generic nouns such as "duration", "time", "value", add nothing to the score and never create a candidate on their own. Filler ("I want to …", "싶다") is dropped; an abbreviation that starts with a digit stays whole (`2FA` → two-factor, TwoFactor).
3. At most 2 per kind (API → table → service → shared library → screen, 10 in total). One symbol per file.
4. When only a screen matches, the search widens one step to the APIs that screen calls and the tables those APIs use (the flow index).

It uses the static analysis of `internal/impact` as is (the same graph as the app's impact screen, no AI, no run record is stored).
Output: `seeds`, `seedFrom: files|task`, `startedFrom[{seed, kind: api|table|service|lib|screen, why}]` (the chosen start points and reasons for `task`), `files[{file, score, why}]` (in the order to look at them),
`apis[{route, file, callers}]` (server routes one step from the changed files), `tables[{name, ops, via}]`,
`areas[{name, files, changed, components}]` (areas of the changed files first), `policies[{id, title, grade, gradeLabel, status, on}]`,
`taskCards` (cards that ground the sentence, for `task`), `people[{name, share, files}]` (candidates to ask),
`tests{files, untested}`, `changedTogether[{file, with, confidence}]` (files that often changed together although static analysis does not link them),
`unseen{counts, items[{kind, where, note}], always}` (what was not visible), `stats{reached, files, sources, truncated}`.

### `other_repos` — code of other repositories tied to a change

| Input | |
| --- | --- |
| `files` (required) | the changed files with their changed lines on the new side: `path:12-40`, `repo:path:12-40`, `path#symbol`, or `path` for the whole file |
| `repo` | absolute folder of your checkout of the changed repository (your lines are then matched to the indexed commit with git), or its name |

Follows the code graph from the changed lines to an HTTP route or request, crosses to the other side and returns the code there. No AI.
Output: `changed` (the functions and files the lines belong to), `links[{kind: called_by|calls|same_table, what, here, steps, there{at, in, code}, op, readers[{at, in, code}]}]`. `readers` are the places that use the answer of the request.
Ties through queues, shared packages or names built at run time are not found; `notes` says so when nothing is.

### `search_code` — find exact text

| Input | |
| --- | --- |
| `text` (required) | exact text, 3 letters or more, case matters |
| `repo` · `path` | only this repository · only paths that contain this text |
| `tests` | also test and generated files |

Output: `files[{file, count, lines[{line, text}]}]` (3 lines per file), `partial` when more files match than were scanned.

### `read_code` — read lines of an indexed file

| Input | |
| --- | --- |
| `file` (required) | `repo:path`, `repo:path:120` or `repo:path:120-180` |
| `start` · `end` | first and last line; at most 200 lines are returned |

Returns numbered lines as text, with the commit they come from. The text is the indexed commit, not your checkout. Files atlas excludes are not there, and anything that looks like a secret is masked. Paths on the do-not-send list of the workspace are held back in `other_repos`, `search_code` and `read_code`.

### `business_rules` — business rules

| Input | |
| --- | --- |
| `query` | search over titles and claim sentences (trigram index for 3 or more characters) |
| `id` | one card with all claims and evidence quotes |
| `area` | narrow to a business area name |
| `status` | review status. When empty, `rejected` (what a person marked wrong) is left out |

Output: `grades` (what the grades mean), `cards[{id, title, grade, gradeLabel, status, conflict, area, claims[{text, grade, status, evidence[{kind, where, state, literalOK, quote}]}], moreClaims}]`.
A list shows 3 claims and 1 evidence per card; `id` shows everything with quotes (240 characters).

### `ask` — ask

| Input | |
| --- | --- |
| `question` (required) | the question |
| `ai` | `false` to answer without AI. When empty, the workspace setting applies |

The same engine as the app's Ask (`ask.Engine`). It builds an evidence pack E1…; when AI is on (L6) and the outbound consent covers the current setting,
it gets an answer that cites only that evidence and verifies the citations locally. When AI is off it returns the evidence pack only. Conversations are not saved.
Output: `mode: llm|pack_only|error`, `aiOff` (why AI was not used), `terms`, `claims[{text, grade, gradeLabel, conflict, refs}]`,
`unknowns[{question, why}]`, `unseen`, `removedByCheck`, `evidence[{ref, from, where, card, matched, quote}]` (cited ones first).

### `journeys` — user journeys

| Input | |
| --- | --- |
| `query` | a business name, a step sentence or a code name (screen, API, service, table) |
| `id` | the step descriptions and code flow of one journey |
| `area` | narrow to a business area name |

Output (list): `journeys[{id, name, area, screen, function, steps, match}]` (`steps` is null when there is no description yet).
Output (`id`): `journey`, `stale`, `steps[{n, text, unknown, cards, branches}]`, `trace[{level, kind, label, where}]` (at least 30 steps).
It never generates a description (that is an AI call, so it happens in the app).

## What read-only means

- It does not use `workspace.Manager`. The Manager migrates the database and starts the job queue, and starting the queue turns another process's (a running atlas app's) `running` jobs back to `queued`.
- `atlas.db` and the workspace database are opened with `PRAGMA query_only`. If a read path tries to write, it fails loudly instead of being silently changed.
- One exception: only when `ask` really calls AI, a write connection is opened for the length of that call so it records `llm_calls`, `egress_log` and `llm_outputs` (the citation-check record) exactly like the app.
- A schema older than the binary is refused (migrating is the app's job). A different code index version is reported in `notes`.
