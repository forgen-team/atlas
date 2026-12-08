# atlas architecture

This document is a map of the code for people who want to read, change or extend atlas. It describes how the pieces fit together and where to add things. For installation and daily use see [README.md](../README.md); for what leaves your machine see [SECURITY.md](../SECURITY.md).

Contents

1. [What atlas is](#1-what-atlas-is)
2. [Components](#2-components)
3. [Data flow](#3-data-flow)
4. [Storage](#4-storage)
5. [Design principles](#5-design-principles)
6. [Optional host app mode (Witems)](#6-optional-host-app-mode-witems)
7. [Extending atlas](#7-extending-atlas)

---

## 1. What atlas is

atlas turns the material of a software organisation (git repositories, pull requests, issues, wiki pages, chat threads) into a **knowledge map with evidence**: the system map, business rules, decision history, ownership, risk zones, terms and open questions. Everything is collected and analysed on your own machine. The core is deterministic: parsing, graph building, rule extraction, grading and citation checks are plain code, not model calls. A language model is optional, is off by default, and only rewrites or answers from a bounded evidence pack; whatever it writes is shown only after every sentence passes a local citation check. What the evidence cannot support is not guessed: it becomes an "unknown" and turns into a question for a person.

It ships as one Go binary (`cmd/atlas`) that embeds a React web UI, stores everything in SQLite (pure Go, no CGO) and serves the UI on `127.0.0.1`. The same binary also offers a command line (`atlas init`, `sync`, `extract`, `graph`, `policy`, `ask`, `impact`, `eval`, ...) and a read-only MCP server (`atlas mcp`) so a coding agent can query the map.

Module path: `github.com/forgen-team/atlas`. Go 1.26+ (see `go.mod`).

---

## 2. Components

The repository layout:

```
cmd/atlas/            the single binary: HTTP server, CLI subcommands, MCP entry point
internal/             all Go packages (grouped below)
migrations/           SQL for atlas.db (the app database)
migrations/workspace/ SQL for each workspace database
web/                  React + TypeScript UI (Vite); built output is embedded by internal/webui
docs/                 documentation
scripts/, packaging/  grammar build script, release checks, Homebrew template
poc/                  small proofs of concept (parser)
```

`cmd/atlas` is thin. `main.go` loads config, opens `atlas.db`, builds the HTTP router and starts it. Each `cli_*.go` registers its own subcommands and background job kinds from `init()` through `registerCLI` and `registerJob` in `registry.go`, so a new feature does not edit a central switch. `connectors.go` imports the connector packages for their registration side effect.

### 2.1 Collection

| Package | Role |
|---|---|
| `internal/connector` | The `Connector` interface (`Test`, `Pull(cursor)`), the registry of source kinds, the `raw_items` upsert (text is masked before it is stored) and the `pull` job. Connectors are read-only: they never call write APIs. |
| `internal/connector/git` | Local git repositories and submodule handling (runs read-only git commands). |
| `internal/connector/bitbucket`, `jira`, `confluence`, `notion`, `slack` | External sources, each registered under its own kind. `atlassian` holds the client shared by Jira and Confluence. |
| `internal/connector/viaclaude` | Variants `jira-claude`, `confluence-claude`, `slack-claude`, `notion-claude` (and `bitbucket-claude`) that read through connectors already attached to the Claude CLI instead of a stored token. |
| `internal/snapshot` | Pins a git source at its HEAD commit: every tracked file becomes a `files` row, contents are masked into `file_blobs` once per hash, and `code_fts` indexes the latest snapshot. Taking the same snapshot twice does nothing. |
| `internal/history` | Incremental `git log --numstat` analysis: commits, identity merging, churn, ownership, knowledge islands, hotspots, change couplings. |
| `internal/linkchain` | Deterministic links between PRs, issue keys and commits (for example a PR that references an issue key, a merge commit found in a git source). |
| `internal/collector` | The Mac side of the optional Witems link: `collector.json`, the scheduled daily run. |
| `internal/collectnow` | The "collect now" action from the UI: the same work as one run of `atlas collector` for one workspace. |

### 2.2 Extraction

| Package | Role |
|---|---|
| `internal/parse` | tree-sitter grammars (TypeScript, TSX, plus Vue single-file components) compiled to WASM and run with wazero, so parsing is pure Go. `internal/parse/GRAMMARS.md` explains how the WASM is built (`scripts/build-grammars.sh`). |
| `internal/extract` | The static extractor for TS/JS/Vue. For one snapshot it writes `symbols`, `edges` (import, call, HTTP, DB, submodule, route), `routes`, `http_calls`, `db_tables` and an `unseen` list of things it could not follow (dynamic imports, string-keyed events, and similar). Import resolution understands `tsconfig` paths and `package.json`. |
| `internal/extract/rulepack` | JSON **rule packs** that tell the extractor which call shapes mean routes, outgoing HTTP calls, table definitions and table uses. Built-in packs live in `rulepack/packs/`; users can add their own. See [RULE-PACKS.md](RULE-PACKS.md). |
| `internal/filerole` | Classifies files as code, test, generated, config or doc, and repositories as code, doc or config. Noise (tests, generated files, doc and config repositories, workspace-excluded paths) is left out of the map, flows, impact and question packs unless asked. Nothing is deleted. |

### 2.3 Graph and cards

| Package | Role |
|---|---|
| `internal/graph` | Groups code files into components and areas, builds the component graph, and writes the `system` cards. Grouping is deterministic, per repository. |
| `internal/flow` | Read-side flow views computed without a model: the system flow (repositories, APIs, services, tables), the flow of one business area, the trace of one feature, journeys and ER diagrams. Works on an in-memory index of the latest snapshots. |
| `internal/policy` | Business-rule candidates from code (constants, guarded conditions, validation schemas, state transitions, error messages, permission checks, test names, date and time rules), grouped per symbol, scored, filtered by a noise table, and matched against documents and tickets. Produces `policy`, `term` and `question` cards. |
| `internal/cards` | Card CRUD, claims, the review state machine and reviews, links, claim grading through `internal/evidence`, and re-anchoring after new snapshots. |
| `internal/review` | Builds the review queue: claims whose evidence changed, claims whose evidence conflicts, questions for senior colleagues, and unreviewed claims. Read-only. |
| `internal/narrate` | The optional model pipeline that words cards (usage points L1 to L5, L8, L9 for user journeys and L10 for business area drafts). Every call goes through `internal/egress`, every sentence through `internal/verify`. |
| `internal/impact` | Change-impact analysis. From changed files or symbols, a branch or commit diff, or a pull request, it walks the static graph backwards (who imports, calls or requests this over HTTP), scores nodes by depth and edge certainty, and adds other users of the same tables, files that often change together, related policy cards, tests, and the analysis limits. An optional L7 summary goes through `internal/egress`. |
| `internal/codeview` | The list of code targets a person recently opened (standalone app only). |

### 2.4 Evidence and verification

| Package | Role |
|---|---|
| `internal/evidence` | Stores evidence (what a claim rests on, with a locator a person can open and an anchor for change detection), computes span hashes over normalised code tokens, checks a claim's literals against evidence quotes, and **grades claims** (`code`, `doc`, `inferred`, `unknown`). |
| `internal/verify` | The shared citation check. A model-written sentence is checked locally and deterministically before it is stored or shown: cited ids must exist in the pack, the locator must exist in the database, literals in the sentence (numbers, identifiers, quoted strings, issue keys) must appear in the cited quotes. Sentences that fail are dropped or moved to unknowns, and the per-sentence log is recorded. |
| `internal/redact` | Masking and exclusion. At collection time: paths that are never stored, and secret and personal-data masking of stored text. Before sending (`Outbound`): the same filters again, plus the user's do-not-send list and a request size limit. |

### 2.5 Questions and models

| Package | Role |
|---|---|
| `internal/ask` | Question answering. Builds an evidence pack deterministically from cards, symbols and routes, code full-text search and documents or tickets; optionally asks a model to answer only from the pack; verifies the citations; grades the claims; keeps threads, turns and prediction diffs. Can save an answer as a card or put an unknown into the questions. |
| `internal/llm` | The router for model calls, by usage point `L1` to `L10`, to a provider: `claudecli` (the local Claude CLI), `anthropic` (API) or `none`; any other provider name is refused and nothing is sent. It only sends and records usage; masking and persistence are the caller's job. With `none` it creates no HTTP client and no process. Daily call and cost caps live here. |
| `internal/egress` | The only way atlas sends workspace data to a model. Wraps the router per workspace: provider settings, do-not-send list and size limit (`redact.Outbound`), per-point switches, daily caps, consent before the first outbound call, and records of every call (`llm_calls`, `egress_log` without the payload, `llm_outputs`). |
| `internal/mcpserver` | The local, read-only MCP server (`atlas mcp`, stdio). See [MCP.md](MCP.md). |

### 2.6 Storage and jobs

| Package | Role |
|---|---|
| `internal/store` | SQLite storage (`modernc.org/sqlite`) and the migration runner. |
| `internal/workspace` | The workspace manager: the list lives in `atlas.db`, each workspace has its own database file and its own job queue. |
| `internal/jobs` | A single-process job queue on the workspace database's `jobs` table: kinds with handlers, states `queued`, `running`, `done` or `failed`, attempts, idempotency by input hash, N workers, and recovery of jobs left running by a stopped process. |
| `internal/secrets` | Connector token storage: OS keychain, environment variable name, or an encrypted sealed file. |
| `internal/config` | Settings with working defaults; `ATLAS_*` environment variables. |
| `internal/id` | ULID ids and UTC timestamps used across the schema. |

### 2.7 Screens and API

| Package | Role |
|---|---|
| `internal/http` | The HTTP surface: `/healthz`, the `/v1` JSON API (one file per feature area) and the embedded UI. In standalone mode it refuses non-loopback hosts, proxied requests and foreign origins. |
| `internal/webui` | Serves the built frontend, embedded into the binary from `internal/webui/dist` (`make web`). |
| `web/` | The UI source: Vite, React, TypeScript, Tailwind. `web/src/pages/` has one folder per area (`today`, `ask`, `code`, `knowledge`, `settings`, `ops`); shared pieces are in `web/src/shared/`. The main sections are Today, Ask, Code and Knowledge; settings and evaluation are reached separately. |

### 2.8 Evaluation and self-checks

| Package | Role |
|---|---|
| `internal/eval` | Golden-set evaluation: questions the user knows the answer to, runs that ask each question through `internal/ask` (and `internal/impact` for change questions), the user's judgments, and nine metrics computed deterministically from stored facts and judgments, with a pass-line table. See [EVAL.md](EVAL.md). |
| `internal/golden` | A queue of samples drawn from atlas's own output (policy candidates, impact results, answers) that a person judges one by one; the judgments are the ground truth for the audit's golden metric. Only ids and locations are stored. |
| `internal/audit` | An automatic self-check harness. It measures deterministic outputs (impact, owners, routes, policy candidates, areas) against independent sources a team already has (git history, PRs, issue assignees) and stores one row per run in `audit_runs`, so runs can be compared over time. Every number is an estimate; a metric with missing evidence is recorded as no data, not as a failure. |

### 2.9 Export

| Package | Role |
|---|---|
| `internal/export` | Sends confirmed `policy` and `term` cards to an external review-card app (`punisher`) by a deterministic question and answer template, or exports them as JSON or CSV when no address is configured. |

---

## 3. Data flow

### 3.1 Pipeline

```mermaid
flowchart LR
    subgraph Sources
        G[git repositories]
        X["PRs, issues, wiki, chat<br/>(bitbucket, jira, confluence, notion, slack)"]
    end
    G --> SN[snapshot<br/>files + masked file_blobs]
    G --> HI[history<br/>commits, ownership, coupling]
    X --> RI[connector pull<br/>raw_items, masked]
    SN --> EX[extract<br/>symbols, edges, routes, tables]
    EX --> GR[graph<br/>components, areas, system cards]
    EX --> PO[policy<br/>candidates + document match]
    RI --> LC[linkchain]
    HI --> LC
    PO --> CA[(cards, claims, evidence)]
    GR --> CA
    LC --> CA
    CA --> GD[evidence grading<br/>code / doc / inferred / unknown]
    GD --> UI
    CA --> AS[ask<br/>evidence pack]
    EX --> IM[impact<br/>static graph walk]
    AS --> UI[web UI, CLI, MCP]
    IM --> UI
    CA -. re-anchor on new snapshots .-> RE[needs_recheck / orphaned]
```

The same flow as text, with the job that runs each step:

```
git repo ──snapshot──▶ files, file_blobs (masked), code_fts          job: snapshot
        ──history───▶ commits, identities, metrics, couplings        job: history
sources ──pull──────▶ raw_items (masked at collection), raw_items_fts job: pull
snapshot ─extract───▶ symbols, edges, routes, http_calls, db_tables   job: extract
extract ──graph─────▶ components, areas, component_edges, system cards job: graph (graphjob)
extract ──policy────▶ policy_candidates → policy / term / question cards job: policy
all ──────cards─────▶ cards, claims, evidence, links
cards ────reanchor──▶ needs_recheck / orphaned when evidence changes  job: reanchor
cards ────ask───────▶ evidence pack → (optional model) → verified answer
extract ──impact────▶ reached nodes by depth and certainty            job: impact
```

Every analysis result carries the snapshot it was computed from. Analysis reads the stored `raw_items` and `file_blobs` again, so changing analysis logic does not require re-collecting.

### 3.2 Where a model is involved and where it is not

The default provider is `none`. In that state everything below runs with no network traffic other than the connectors you configured.

| Step | Model involved? |
|---|---|
| Collection, masking, snapshots, history, link chain | Never. |
| Parsing, extraction, rule packs, file roles | Never. |
| Component and area grouping, system cards | Never. |
| Policy candidate extraction, document and ticket matching, scoring | Never. |
| Evidence storage, span hashing, literal checks, **grading**, conflict flags | Never. A grade is computed from the kind of evidence and a mechanical comparison; the model does not choose it. |
| Re-anchoring after new snapshots | Never. |
| Impact analysis (graph walk, scoring, co-change, tests) | Never. An optional L7 summary may use a model. |
| Evidence pack for a question | Never. The pack is built by search over the stored indexes. |
| Answer text for a question (L6) | Optional. With `--no-llm` or provider `none`, atlas returns the evidence pack only. |
| Wording of cards, filtering of PRs and threads, decision reasons, component descriptions, term pairing, question polishing, journey descriptions, business area drafts (L1 to L5, L8 to L10) | Optional, through `internal/narrate`. |
| Evaluation runs with `--no-llm` | Never. |

When a model is used, the path is always the same:

```
ask / narrate / impact summary
        │ evidence pack (ids E1..En, bounded size)
        ▼
 internal/egress ── consent? caps? do-not-send list? size limit? ──▶ refuse
        │ redact.Outbound (mask again)  +  egress_log record
        ▼
 internal/llm.Router ──▶ claudecli | anthropic      (none: no client exists)
        │ structured output
        ▼
 internal/verify ── ids exist? locators exist? literals in quotes? ──▶ drop / unknown
        │ only sentences that pass
        ▼
 evidence grading (deterministic) ──▶ stored card / shown answer
```

Model usage points are named `L1` to `L10` (`internal/llm/types.go`). Each point can be switched on or off per workspace in the settings, and each has a default model tier.

### 3.3 Edges and certainty

The call and dependency graph stores the kind of each edge, because impact analysis scores by it. The `edges.kind` values are `import`, `call_resolved`, `call_name_only`, `http`, `submodule`, `db` and `route`. `call_name_only` and string-matched `http` edges are weaker than resolved imports and calls, and impact results say so. A string-matched `http` edge into another repository is only kept when the match carries weight: a call to a concrete outside host (`https://slack.com/…`) reaches only the repository its host names, the route must share a literal path segment with the call (a route of parameters only, `/:id`, matches nothing across repositories), and when nothing in the call names the target repository, a target is dropped when it has less than half the distinct routes of the calling repository's main target and fewer than three distinct routes of its own (`internal/extract/httpweak.go`; a second back end such as an auth service reached over dozens of routes stays). Unrelated repositories that happen to share `/api/auth/login` are therefore not linked. Import edges also record the names they take (`names`, and the `symbols` those resolve to through re-exports), so the impact of one symbol keeps only the files that import that name; a file that uses the module whole (a namespace passed on, `import()`) is shown as `file_import`, not as a confirmed static link. Links between knowledge items (`links`) record how they were found (`method`), for example from static analysis, a string match, history, a textual reference, or a human.

### 3.4 What atlas does not follow

Static analysis is TypeScript, JavaScript and Vue first. Dynamic links (event buses, queues, dependency-injection tokens, dynamic imports, config-driven routes) are not followed. They are listed in the `unseen` table and shown as "not visible" so a reader does not mistake silence for absence.

---

## 4. Storage

### 4.1 Data folder

The default data folder is `~/Library/Application Support/Atlas` on macOS and `~/.local/share/atlas` elsewhere (or `$XDG_DATA_HOME/atlas`). Override with `--data-dir` or `ATLAS_DATA_DIR`.

```
<data folder>/
  atlas.db                 the app database: the workspace list (and Witems-mode tables)
  workspaces/<id>.db       one SQLite file per workspace
  master.key               only when the sealed-file secret store is used (mode 0600)
  rules/*.json             optional user rule packs, applied to every workspace
  workspaces/<id>/rules/   optional user rule packs for one workspace
```

A workspace is one file. Deleting it removes that organisation's material; the settings screen offers this, with the name typed to confirm.

### 4.2 Two kinds of database

- **`atlas.db`** is opened and migrated at startup from `migrations/*.sql`. It holds the `workspaces` table and, for the Witems app mode, the collector token hashes and the collection plan (`collector_tokens`, `collect_plan`, `collect_requests` and related state).
- **`workspaces/<id>.db`** is opened by `internal/workspace` the first time a workspace is used and migrated from `migrations/workspace/*.sql`. It holds that workspace's sources, raw items, snapshots, files, symbols and edges, components, commits and metrics, policy candidates, cards with claims and evidence, ask threads, impact runs, evaluation data, model call records and the `jobs` queue.

Both are SQLite files accessed through `modernc.org/sqlite` (no CGO), so the binary cross-compiles.

Main tables of a workspace database, by area:

| Area | Tables |
|---|---|
| Sources | `sources`, `credentials` (references only), `raw_items`, `raw_items_fts` |
| Code | `snapshots`, `files`, `file_blobs`, `code_fts`, `symbols`, `edges`, `routes`, `http_calls`, `db_tables`, `unseen`, `extract_runs` |
| Structure | `components`, `component_files`, `component_edges`, `areas`, `graph_runs` |
| History | `commits`, `commit_files`, `identities`, `identity_aliases`, `metrics`, `couplings`, `history_cursors` |
| Knowledge | `cards`, `cards_fts`, `claims`, `evidence`, `claim_evidence`, `links`, `reviews`, `recheck_events`, `policy_candidates`, `policy_events` |
| Questions | `ask_threads`, `ask_turns`, `impact_runs` |
| Models | `llm_calls`, `egress_log`, `llm_outputs`, `narrate_outputs`, `narrate_flags`, `settings` |
| Evaluation | `eval_items`, `eval_runs`, `eval_results`, `golden_judgments`, `audit_runs` |
| Export | `exports` |
| Queue | `jobs` |

### 4.3 Migrations

- SQL files are embedded into the binary (`migrations/embed.go`, `migrations/workspace/embed.go`).
- `store.Migrate` applies the files in name order. Each file runs in its own transaction together with its `schema_migrations` row, so a failed file leaves no partial state.
- A migration whose first line is `-- atlas:foreign_keys=off` runs with foreign keys off (needed for SQLite's table-rebuild procedure when a `CHECK` constraint must change); the whole database is checked with `PRAGMA foreign_key_check` after commit.
- Workspace files are numbered with gaps (`001_init.sql`, `010_history.sql`, `060_extract.sql`, ...). New files must sort after the existing ones.
- The read-only MCP server never migrates: it refuses a workspace database older than the binary's schema and tells you to start the app once. Receiving a full copy from another machine (Witems mode) likewise refuses a newer schema.

### 4.4 Secrets

Connector tokens are not stored in the database. The database keeps a reference only:

1. The operating system keychain (macOS Keychain) is preferred; the database stores the keychain item name.
2. Where there is no keychain (containers, Witems mode), a **sealed file**: the value is encrypted with XChaCha20-Poly1305 under a master key taken from `ATLAS_MASTER_KEY` or from `<data folder>/master.key` (created with mode 0600).
3. A token passed as an environment variable (`--token-env VAR`) is stored by variable name only.

Tokens are never returned to the browser; only the last four characters are shown. See [SECURITY.md](../SECURITY.md).

### 4.5 Environment variables

Documented in the code and the README: `ATLAS_PORT`, `ATLAS_DATA_DIR`, `ATLAS_OPEN_BROWSER`, `ATLAS_MODE`, `ATLAS_LISTEN`, `ATLAS_MASTER_KEY`, `ATLAS_MCP_WORKSPACE`, `ATLAS_PUNISHER_URL`, and the machine-level model knobs `ATLAS_LLM_PROVIDER`, `ATLAS_LLM_PROVIDER_<point>`, `ATLAS_LLM_MODEL_<point>`, `ATLAS_LLM_CLAUDE_BIN`, `ATLAS_LLM_MAX_CALLS_PER_DAY`, `ATLAS_LLM_MAX_USD_PER_DAY`. The Witems app mode adds the variables listed in section 6.

---

## 5. Design principles

These are properties the code is organised to keep. When you change something, check that you have not weakened one of them.

1. **Every claim has evidence and a grade.** Knowledge is stored as cards, a card as sentence-sized claims, a claim with zero or more pieces of evidence. Evidence has a locator a person can open (repository, path, lines, commit; or PR number, issue key, document id and version, Slack channel and thread) and an anchor (a span hash over normalised tokens, a symbol path, a content version) used to detect change.
2. **Grades are computed from evidence, never chosen by a model.** `evidence.GradeClaim` returns:
   - `code`: every literal of the claim (number, identifier, quoted string) is found in the union of its code-span quotes;
   - `doc`: otherwise every literal is found in the union of its document, ticket, PR, commit or chat quotes, and the evidence does not conflict;
   - `inferred`: anything else (nothing to check, failed checks, metrics, human interpretation);
   - `unknown`: no live evidence.

   A card's grade is the weakest of its claims. A `conflict` flag marks claims whose quotes state different numbers for the same thing (for example a document and the code disagree); it is surfaced for review, not hidden. Human confirmation does not raise a grade: the grade (kind of evidence) and the review status (what a person decided) are two separate axes.
3. **Unknown becomes a question.** If a claim has no verified evidence it is not emitted as a claim. Unknowns reported by an answer, and gaps found by the policy and document comparison, become `question` cards that a person can route to someone who knows. Answers can say what they could not see.
4. **Only verified sentences are shown.** Whatever a model writes goes through `internal/verify` first; a sentence whose citations do not check out is dropped or turned into an unknown, and the log of what was dropped is kept.
5. **The model never picks files.** atlas builds the evidence pack by search, and the model can only cite ids inside the pack. This keeps weaker or replaceable models safe: an unsupported fact cannot get through.
6. **Deterministic by default.** The map, rule candidates, impact, grading and checks need no model. Results are sorted on fixed keys, so the same data gives the same answer, and every result is tied to a snapshot for reproducibility.
7. **Nothing leaves the machine by default.** A workspace's default provider setting is `none`. When `none` is set, the router creates no HTTP client and starts no `claude` process; the only network traffic is the connectors you attached. This is covered by tests.
8. **Consent, scope and a record when something does leave.** Before the first outbound call there is a preview (how much evidence, estimated tokens and cost, a masked sample) and the user must consent; changing the provider or destination asks again. Only the masked evidence pack is sent, never the repository or the database. Every call is recorded in `egress_log` (which evidence ids, where, how many bytes, how many masked values, the body's hash, not the body). Daily call and cost caps apply.
9. **Double masking.** Secrets and personal data are masked when material is collected (before it is stored) and again immediately before a request is sent, with the user's do-not-send list (paths, chat channels, project keys) and a size limit applied at that second point. Default exclusions keep files such as `.env*`, key files and dependency or build output out of storage.
10. **Read-only toward sources.** Connectors only read; tokens need no write scope.
11. **Evidence ages, so it is re-checked.** When a new snapshot arrives, code evidence is re-anchored by symbol and span hash: a moved range only updates line numbers, a changed range moves a confirmed claim to `needs_recheck` with the before and after stored, a vanished one becomes `orphaned`. Document evidence is re-checked when its version changes and the quote is no longer present.
12. **State what was not seen.** Analysis limits are data (`unseen`), shown next to results.
13. **A workspace is one file, owned by one person.** There is no shared server in the standalone app; what the collector can read is what the owner sees.
14. **Judge the tool with known answers.** The evaluation and audit packages exist so changes to rules can be measured before and after against questions with known answers, git history and review data.

Card kinds are `system`, `policy`, `decision`, `term`, `tacit` and `question` (`cards.Kinds`). Review status is `unreviewed`, `confirmed`, `rejected`, `asked`, `needs_recheck` or `orphaned`. A card's origin is `extracted` (deterministic), `narrated` (model-worded, verified) or `human`. In the current code the producers are: `system` from `internal/graph`, `policy`, `term` and `question` from `internal/policy`, `decision` from `internal/narrate`, `tacit` and `question` from saving an answer or an unknown in `internal/cards` and `internal/ask`. The initial schema's CHECK constraint also lists `person` and `risk`; nothing creates cards of those kinds, so the code does not accept them (migrations only add, so the constraint stays). Ownership and risk statistics are computed by `internal/history` and shown on a component, not stored as cards.

---

## 6. Optional host app mode (Witems)

atlas can also run as an app inside a host shell called Witems, a personal-server product from the same team. The host shell is not public and this mode is only in the in-house build (Go tag `witems`); its server, upload and web-remote sources are **not part of this repository**. The public binary has no such routes (`make check-public` checks it). [HOST-MODE.md](HOST-MODE.md) says what is and is not here, and `SECURITY.md` section 6 describes the boundary of the in-house mode.

Relevant code that is here: `internal/collector`, `internal/collectnow` and the tagged seams listed under *Build tags* in section 7.

---

## 7. Extending atlas

Run the tests first so you know the baseline:

```sh
make test      # go vet ./... && go test ./... && (cd web && npm run typecheck && npm run lint && npm test)
```

`make web` builds the UI into `internal/webui/dist` (needed before `go build` embeds a real UI); `make build` produces a universal macOS binary.

**Build tags.** The default build (`make build`, `make test`, releases) is the public one. Two features live behind Go build tags and a matching web define, so the public binary and bundle carry neither their code nor their routes:

| Tag | Go | Web (`__WITEMS__` / `__PUNISHER__`) |
|---|---|---|
| `witems` | the Witems side of `internal/collector` (`config.go`, `link.go`, `requests.go`, `targets.go`, `agent.go`, `systemd.go`); `internal/http` `import_witems.go`·`today_witems.go` (the server, upload and CLI sources of this tag are in the in-house tree only) | 설정 › 수집's Witems parts, 오늘's Witems hint |
| `punisher` | `internal/export`, `cmd/atlas/cli_export.go`, `internal/http/export.go` | 설정 › 복습으로 보내기 |

In-house builds turn both on (`-tags witems,punisher`, `npm run build:internal`); this repository does not carry the in-house packages, so only the public build is supported here. Tagged code adds itself from `init` (CLI commands through `registerCLI`, routes through `httpapi.Link`, `workspaceMounts`, `mountImport`), so untagged files never name it. `make check-public` builds the public binary and fails if a Witems or punisher package or route is in it.

### 7.1 A new source connector

1. Create `internal/connector/<kind>/` with a `Kind` constant and a type that implements `connector.Connector`:
   - `Test(ctx) (Scope, error)` reports what a token can see and warns about write scopes;
   - `Pull(ctx, cursor) (Batch, string, error)` returns one page of `Item`s and the next cursor, and `Batch.Done` when it has caught up. Pulls are incremental by cursor.
2. Register it from `init()` with `connector.Register(Kind, factory)`, where the factory builds the connector from a `connector.Source` and its resolved secret.
3. Add a blank import in `cmd/atlas/connectors.go` so the binary links it.
4. Allow the kind in the `sources.kind` check constraint: this needs a new migration under `migrations/workspace/` (look at `150_sources_claude_kinds.sql` for the table-rebuild form, which uses the foreign-keys-off marker).
5. Only read from the remote. Do not mask yourself: `connector` masks item text with `redact` when it upserts into `raw_items`.
6. If the new items should become evidence, add or map an evidence kind in `internal/evidence` (existing kinds: `code_span`, `commit`, `pr`, `pr_comment`, `issue`, `issue_comment`, `doc_section`, `slack_thread`, `metric`, `human`) and decide its grading tier in `evidence/grade.go`.
7. Test with a fake HTTP server, as the existing connector packages do.

Git sources are different: they are added with `atlas source add-git` and handled by `internal/connector/git` and `internal/snapshot`, not by the `Register` registry.

### 7.2 Language and framework rules (rule packs)

Frameworks are taught to the extractor through JSON rule packs, not Go code. Add a pack to `internal/extract/rulepack/packs/` (embedded in the binary), or drop one into `<data folder>/rules/` or `<data folder>/workspaces/<workspace id>/rules/` without rebuilding. A pack with the same `name` as an earlier one replaces it. Use `atlas rules <workspace>` to see the packs a run would use and any problems, and `atlas extract <workspace> --force` to re-run after changing a pack. The format is in [RULE-PACKS.md](RULE-PACKS.md).

A new **language** is a bigger change: a grammar in `internal/parse` (built by `scripts/build-grammars.sh`), an analyzer in `internal/extract`, and an entry in `rulepack`'s language table. Today `javascript` (TS, TSX, JS, JSX, MJS, CJS and Vue `<script>`) is the only language with a grammar.

### 7.3 A new card kind or a new card producer

- **A new producer of an existing kind** (the common case): write the package, create cards through `internal/cards` with claims and evidence, and let `evidence.GradeClaim` grade them. Register a job in a `cmd/atlas/cli_*.go` `init()` with `registerJob`, and a command with `registerCLI`. Make the job idempotent by input hash.
- **A new kind**: add it to `cards.Kinds` and to the `CHECK (kind IN (...))` constraint of the `cards` table (a new migration that rebuilds the table with the foreign-keys-off marker, since SQLite cannot alter a `CHECK`). Decide its default maximum grade and which evidence kinds support it, and update the UI's card rendering in `web/src/pages/knowledge/`.
- **React to review changes**: `cards.OnStatusChange` registers hooks that run when a card's status changes (the export package uses this to mark an exported card stale).
- **Keep the invariants**: a producer that uses a model must go through `internal/egress` and `internal/verify`; a producer that does not should say so by keeping model code out of its package.

### 7.4 A new analysis, API or screen

- A new background step: a package with a `JobKind` and a `JobHandler`, registered with `registerJob`; keep it re-runnable.
- A new HTTP route: add a file in `internal/http` and mount it from `router.go`. In Witems mode remember that the guard is on by default; standalone-only routes are wrapped accordingly.
- A new screen: add a page folder under `web/src/pages/`, wire it in `web/src/app/`, and add tests next to it (`vitest`).
- A new MCP tool: `internal/mcpserver` (one file per tool; the server is read-only and opens databases `query_only`). Document the input and output in [MCP.md](MCP.md).
- A new evaluation metric or audit check: `internal/eval/metrics.go` or `internal/audit`; see [EVAL.md](EVAL.md).

### 7.5 Where tests live

Go tests sit next to the code (`*_test.go`). Notable fixtures: `internal/extract/testdata/`, `internal/redact/testdata/`, the helper `internal/ask/asktest`, and `internal/flow/flowtest`. Security-relevant behaviour (masking, no network when the provider is `none`, summary and full-copy contents, token handling) is covered by tests, so if you touch those areas expect to add one. UI tests run with `vitest` under `web/`.

### 7.6 Conventions

- Pure Go, `CGO_ENABLED=0`: do not add a dependency that needs cgo.
- Results that a person may read twice must be reproducible: sort on fixed keys, use fixed seeds in samples.
- Never put a token, a secret or a personal value in a log line, an error message or a stored column; reference it instead.
- Do not add a path that sends data to a model without going through `internal/egress`.
