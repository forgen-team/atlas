# Changelog

All notable changes to atlas are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the `v*` tags. atlas is pre-1.0: anything may change between minor versions.

## 0.6.3 — 2026-12-22

### Changed
- The change record is now a weekly release note across all repositories: pick a week to see missed places first (a route, table, column or exported name changed while another repository's latest code still uses the old one), then new, changed and removed or renamed features, contract changes that were fixed together or had no users (folded), and the repositories. The page for a single collected change is gone; its old addresses open its week.
- Each item of a finished week is written up once, on the first collect after the week ends (Monday): what it was before, what it is now and what to do next, with a one-line title and a summary of the week. The text uses commit messages and feature descriptions as well as the code, and every sentence must quote its evidence or it is dropped. A week still going on shows its facts only, with a line saying when it will be written up.
- "What to do" names a place (a file and line from the evidence) and an action there; a step that only asks to check that something still works is left out. Items that describe the same change point to the first one instead of repeating it.
- Evidence chips open a drawer with the code the sentence was written from and what that code is (current code, before the change, a place that uses it). Items not yet written up because of the weekly limit say so; items with nothing to write show no stand-in sentence. The limit is 12 write-up calls a week.
- The list row of a breaking change shows how many places must be fixed, no effect, or not checked yet, decided at collect time. Version tags of the remote are read into `refs/atlas/tags/*`, so releases show without a pull and local tags are left alone.

### Fixed
- A remote with tags that differ only by letter case no longer makes the whole fetch fail on case-insensitive file systems: branches are fetched first and a failed tag fetch is skipped.
- A sentence citing `file.ts:12`, `path/file.ts:10-20` or `repo:path:line` is checked against the line range of the quoted code, so correct line citations are no longer dropped.
- A week written up before an upgrade that changed only the write-up instructions is no longer marked as written from an earlier collect.

### Upgrade notes
- Week notes are written by the model at point L13. Run a collect after the week ends to write it up; earlier weeks keep the notes they have.

## 0.6.2 — 2026-12-22

### Changed
- The change record opens on the latest change, with a list of changes by week on the left; picking one shows it on the right without leaving the page, and `/changes/:id` links open with that change picked. On narrow screens the list folds above the change.
- Each change shows the releases it brought in: `release/*` remote branches and version tags (`v1.2.3`) that the range merged. Deploy tags such as `dev-` or `stg-` are left out. Run a collect once after upgrading to fill the releases of earlier changes.
- Breaking changes show the removed code lines and, for every place that used them, its code line and what happens now ("calls a route that no longer exists", "this import no longer builds", "a query that reads this column fails"), with a verdict: must fix, no effect or not checked. Added and removed features list their screens, API routes, server functions and tables with code lines. The head of a change counts commits, changed files, contributors, releases and breaking changes that must be fixed.

## 0.6.1 — 2026-12-22

### Added
- Feature answers show the path a feature takes: where it is pressed (the handler line, including a confirm dialog that sends the request), the request, the API route and the server functions, each with its code line. Every step lists its checks and refusals (thrown errors, guards, error replies, with the refusal message when one is found), what it saves (table, columns, insert or update), what it reads and what it sends out (events, external calls). The head shows how many steps are drawn out of all, and the rest are listed under "n more steps".
- Change record: each change says which features were added, removed, renamed or improved. Breaking changes (removed or renamed routes, tables, columns and exported names) come first with the places that used them; improved features show the changed lines before and after and the code that uses them outside the changed files. Changes to comments or spacing alone are left out. `GET /changes/weeks` groups the record by week.

### Security
- chi v5.4.0 (security advisories for middleware atlas does not use).

## 0.6.0 — 2026-12-22

### Added
- Claude Code plugin: `/atlas:change-impact` reviews the uncommitted change, a branch or a pull request and says which line breaks, how it behaves before and after, and what to do — also in repositories you do not have open. Install with `claude plugin marketplace add forgen-team/atlas` and `claude plugin install atlas@atlas`.
- MCP tools `other_repos` (code of other repositories tied to the changed lines by requests and tables), `search_code` (exact text in every indexed repository) and `read_code` (lines of an indexed file). They use no AI and hold back the paths on the do-not-send list of the workspace.
- Change impact answers read the code: every problem says what happens now, what happens after the change and what to do, with the code lines it stands on. Problems, affected places and people to talk to are listed in full, and files that only share the words of the question are kept in a list of their own.
- Feature answers show where a feature is used, the order of its steps and a one-sentence conclusion, and read further code for what they could not confirm before asking a person.
- Feature descriptions, a feature map with a structure map above it, and a change record that lists the features each commit changes or affects.
- Optional search by meaning for feature questions: `atlas embed` with `ATLAS_EMBED_URL` and `ATLAS_EMBED_MODEL`.

### Changed
- Extraction reads more request styles (local wrappers, path builders, URLs put together with `+`), dynamic routes, injected services, queue hand-offs and requests sent by tests.

### Fixed
- MCP: a feature question no longer fails on the read-only connection when it looks up recent commits.

### Upgrade notes
- The extractor version changed. Run `atlas extract <workspace>` once after upgrading; until then the workspace answers without its code index.

## 0.5.6 — 2026-12-08

### Added
- MCP: every tool answer carries `indexedSources` in its JSON head — one entry per code source with the `commit`, `committedAt` and `snapshotAt` of the latest finished snapshot, and `indexedAt` when its code index was built with this atlas's extract version. It is read again on every answer, so a client can compare `commit` with its own checkout to tell whether the index is behind. Left out when the workspace has no code snapshot; document sources are not listed. See the field table in `docs/MCP.md` (Korean: `docs/MCP.ko.md`).

## 0.5.5 — 2026-12-08

### Fixed
- Policy jobs no longer run out of memory in memory-limited environments (for example a 512 MB container). The word index no longer keeps whole file bodies alive, term pair statistics take less memory, parallel parsers are limited to 2–4, idle parser instances are released after parsing, and atlas sets the Go memory limit to 80% of the container's memory limit (cgroup v1 or v2) unless `GOMEMLIMIT` is set.

### Upgrade notes
- If a policy job ran out of memory after `atlas extract <workspace> --force` on 0.5.4, upgrade to 0.5.5 and run it again. The extracted data does not need to be extracted again.

## 0.5.4 — 2026-12-08

### Added
- Impact questions ("if I add a field to sign-up, how far does it reach?", Korean or English) get an impact map across repositories: the tables the change touches, where they are written and read, migrations, types, and other screens or routes that reach the same code. The answer is split into what to change together, what to check, and what is not affected, and the answer screen shows these sections. Anything outside the map is reported as unknown.
- For an impact question, the target table comes from the data owner first (for example the person table when the new field is a person's attribute). Common suffixes such as "number", "code" or "date" no longer pull in unrelated tables, types are only those the code actually imports, and each place is listed once.

### Fixed
- Extraction: when one function reads a table and then writes to it (select, then insert), both database edges are kept. Before, only the first operation was recorded, so the insert was missing.

### Upgrade notes
- The extractor version did not change, so workspaces extracted before 0.5.4 keep the missing insert edges. Run `atlas extract <workspace> --force` once to get them.

## 0.5.3 — 2026-12-08

### Changed
- Tests: secret-shaped strings in the redact fixtures are now built at test time instead of being stored in the sample files. No change in behaviour.

## 0.5.2 — 2026-12-08

### Fixed
- Releases include Linux binaries (`atlas-<tag>-linux-amd64.tar.gz`, `atlas-<tag>-linux-arm64.tar.gz`, both in `checksums.txt`), so the GitHub Action installs the release binary instead of building from source.
- The example workflow (`docs/examples/atlas-review.yml`) pins the action to a full release tag (`@v0.5.2`) instead of `@v0`, a tag that does not exist. There is no moving major tag; to upgrade, change the pin to a newer release tag.
- README (English and Korean): Linux download and the action's install behaviour match what the release and the action do.

## 0.5.1 — 2026-12-07

- Moved to forgen-team; install with `brew install forgen-team/tap/atlas`.

## 0.5.0 — 2026-12-07

### Added
- `atlas init <folder>`: one command that finds the repositories under a folder, creates a workspace, collects, reads the code, builds the map and policy candidates, then opens the UI. Local folders only — no network, no LLM.
- Local MCP server `atlas mcp` (stdio, read-only), so coding agents can query the knowledge map.
- Extraction rule packs: framework rules are declared as JSON instead of code. Built-in packs for Next.js and Nuxt file-based routing, Prisma and TypeORM models (tables, columns, keys, queries) and Drizzle query kinds.
- Human-judged golden set: a judging queue, import/export, golden metrics and `atlas judge`.
- Business areas can be edited by hand: pin, unpin, rename and confirm.
- User journeys: journeys per button, names people actually use, branch conditions, and broken chains drawn as dashed steps; journey search.
- Code view: feature entry points as targets, area rules, callers and recently viewed code.
- Relationship diagram: Drizzle reads and writes, table keys (PK, NOT NULL, foreign keys), pre-computed system diagram.
- "Collect now" with progress steps.
- Review rows explain themselves: the business title, what disagreed, why, and which judgement.
- Release tooling: goreleaser configuration, a Homebrew formula template and a release guide.
- GitHub connector for pull requests and issues: `github` (token) and `github-gh` (this Mac's `gh` login); GitHub Enterprise through `base_url`.
- `atlas review-pr`: a review comment for a pull request — business rules it touches, impact, people to ask and missing tests — from the CLI or a GitHub Action (`docs/examples/atlas-review.yml`).
- MCP: impact can start from a sentence that describes the change, with starting points by kind (API, table, service, library).
- Real-world Next.js + Prisma apps: client hooks, declared wrappers, the `/api` prefix and full-stack roles.
- Architecture overview: `docs/ARCHITECTURE.md`.

### Changed
- The UI is redesigned around one tab, **Features**: a feature list (what a user can do, with changes in the last 30 days, who to tell and what to watch out for), a feature page at `/features/<name>` (how it works, if you change it, watch out, where the code is) and an ask bar that opens an answer at `/answers/<id>`. It replaces the four sections Today, Ask, Map and Knowledge.
- "If you change it" on a feature page answers *What if I change this?* for an API or a screen: the data it writes and reads, the screens and features it affects, and the people to tell.
- Feature names: a code word by default, a business name when you ask AI to name features; features can be grouped by work (optionally with AI).
- The README screens table, flow description and screenshots show the new UI; the screenshots use the demo workspace only.
- The first `make build` time in the README is the measured one (80 s and 103 s in two independent runs), not an estimate.
- Policy candidates are more precise and are checked against documents.
- Business-area assignment covers more code: first API path segment, repository name, API modules and pinned people.
- "Fix and approve" now edits the claim text; an answered question card becomes a tacit-knowledge card; a single unknown can be turned into a question.
- The UI moved to the shared design packages (tokens, Tailwind preset, components).
- "Check these" redesigned: automatic checks, detaching evidence, one judgement row and a single number.
- Ask uses a shared term bridge (`internal/terms`) with fewer false citation-check failures and regression tests.
- Impact for a symbol follows only the places that import that name (aliases, namespaces, re-export chains).
- The "look here first" ranking is evidence-based, with a precision@k harness.
- Documents and pull requests that only share words no longer count as evidence conflicts; card titles use business wording.
- `ATLAS_LLM_PROVIDER` overrides the workspace LLM setting; `none` means nothing is sent from any point.
- One page width across the standalone app.
- The README screen table matches the current routes; the `person` and `risk` card kinds, which nothing produced, were removed.

### Removed
- The `/ask`, `/map…`, `/knowledge`, `/today` and `/code…` screens. The addresses still work and redirect to the feature page that holds that code or card, or to `/`.
- The evaluation screen (`/ops/eval`) is no longer in the public UI; `atlas eval` and the HTTP API are unchanged.
- The host app mode (a Witems container with its own publish and full-copy upload) is no longer in the public source tree or the public Dockerfile.

### Fixed
- Impact results could blank the whole app (empty lists, missing error boundary); reloading a file address returned 404.
- Impact analysis works on copies made with an older extraction version, and a failed run shows its error code with a one-line hint.
- Follow-up jobs after extraction run once (graph and policy were queued several times).

## 0.4.1 — 2026-11-27

### Changed
- Document rules are also matched against full code text: option objects, long comments, constant names and file names.

## 0.4.0 — 2026-11-27

### Added
- Noise filtering: test files, generated files and documentation-only repositories can be left out, and unconfirmed candidates are marked as such.
- Collection setups can be paused or removed; repositories that disappeared are skipped; Bitbucket pull requests can be selected.
- Easier collection setup: names, resuming an existing setup, creating a setup straight from a repository.

### Changed
- Document rules are matched only against code on the same topic, with strong / weak / none grades.
- Policy candidates from documents keep only normative sentences (results, reports and truncated fragments are dropped).
- Test-file detection is one shared rule (`filerole.IsTest`).

### Fixed
- Wording of the collector install hint.

## 0.2.0 — 2026-11-27

### Added
- Flow view: the whole system, a business area or one feature, followed through the extracted graph without an LLM.
- Impact as a layered graph (depth columns from left to right) and a "look here first" file ranking.
- Shared database tables used by many files are folded behind "show more" in impact results.
- Cross-service links: HTTP calls matched to routes, typed method calls, frontend API modules as flow steps.
- Claude-connected sources (no tokens stored by atlas): Jira, Confluence, Slack, Notion and Bitbucket pull requests through your Claude connectors. Slack DMs and group DMs are blocked in code; default look-back is six months; oversized results are re-read in smaller pages.
- Golden-set drafts generated from issues, documents, Slack and pull requests.
- Automatic self-check harness: estimates impact precision/recall, owners, routes and policy candidates against independent evidence a team already has, and compares runs.

### Changed
- Graph readability: minimum zoom fit, label chips on edges, faint business-area edges that highlight on selection, larger text; zoom controls moved to the top right.
- Graph colors follow the app theme instead of the system theme.
- Faster tool calls to the Claude CLI (started without user hooks).

### Fixed
- Notion page ids no longer absorb trailing hex characters from titles.
- Jira incremental queries no longer miss issues across time zones.
- Citation re-checks in evaluation use the same text as the answer-time verifier; failed answers are excluded from citation metrics.
- CLI timeouts kill the whole process group.

## 0.1.0 — 2026-11-26

First version.

### Added
- Workspaces (one SQLite file each), the git connector, snapshots and a job queue.
- Tree-sitter (WASM, no CGO) parsing for TypeScript, JavaScript and Vue: symbols, imports, calls, routes, HTTP calls, Drizzle tables, Vue template component usage.
- Git history analysis: identity merging, churn, ownership, knowledge islands, change coupling.
- Components, business-area candidates, the component graph and system cards; the map view.
- Policy, term and question cards without an LLM, matched against documents.
- Evidence, grades and re-anchoring when code moves; the cards and review views, with undo.
- Connectors: Bitbucket pull requests (with links to issues and commits), Jira, Confluence, Slack and Notion; credentials in the OS keychain, a sealed file or environment variables.
- LLM router with four providers (off by default), outbound controls with preview, consent and an egress log; two-stage masking of secrets and personal data.
- Ask (with prediction mode), narration and impact analysis, all with a shared local citation verifier.
- Golden-set evaluation: questions, runs, judgements and nine metrics.
- Export of confirmed cards to a companion review app.
- Optional host app mode (see `docs/HOST-MODE.md`).
