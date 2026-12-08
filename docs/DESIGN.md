# atlas design overview

This is a condensed English edition of the design document, written for readers who want to understand what atlas promises and how it keeps the promise. For how the code is organized see [ARCHITECTURE.md](ARCHITECTURE.md).

Notation: figures carry a label — [measured], [estimate], [hypothesis] or [vendor claim]. A judgment without a source is an [estimate].

## 1. Problem and goals

**Problem.** When you join a company, repositories, wiki pages, tickets and Slack threads are scattered, and it takes months to learn which business rules the code enforces, why things are the way they are, and whom to ask. Existing AI tools give plausible answers but do not separate what is a fact from what is a guess, so the answers cannot be trusted and people end up reading the code anyway. We did not find a tool that connects code → components → **business policy**, or one that **invalidates** human-confirmed knowledge when the code changes.

**Goal.** From repositories and related material, produce what "someone two or three years into the company" knows, as seven elements — system map, policies, history and reasons, people, risk zones, terms, and tacit knowledge or open questions — with **every claim carrying verified evidence links and an evidence grade**. What cannot be supported is stated honestly as "unknown → a question to ask a person".

**Non-goals (first version).** Automatic code changes or PRs; runtime tracing (APM, logs); synchronizing per-source access lists for several users (a workspace is one person: "who collected it is who sees it").

**Done criteria.** atlas is measured against a golden set of questions the user knows the answers to (40 questions, 8/10/8/6/4/4 by type: flow, policy, impact, history, owner, trap), judged by a person on correctness, evidence accuracy, honesty about unknowns and usefulness. The nine metrics and their pass lines are defined in [EVAL.md](EVAL.md). Pass lines are estimates, to be adjusted after the first measurement.

## 2. User flow

1. **Connect**: create a workspace, add local repository folders (submodules from `.gitmodules` are recognized, so "this library is shared by three repositories" is shown), and optionally connect sources (GitHub, Bitbucket, Jira, Confluence, Notion, Slack) with read-only tokens. Choose an LLM provider or leave it off; with it off the map, policy candidates and impact analysis (the deterministic parts) still work.
2. **Collect**: deterministic steps (parsing, graph, history statistics) finish first without any LLM, so the map opens early. Narration by an LLM, if enabled, fills in afterwards.
3. **Map**: repository → component (directory, package, route group) → business area (proposed by the LLM, named by a person), each with coverage of the seven elements.
4. **Explore and ask**: browse cards or ask in natural language. Every sentence of an answer shows its evidence grade and links (file:line@commit, PR, ticket key, document section, Slack thread). An optional "predict first" mode asks for your guess before showing the answer.
5. **Impact**: pick a file or symbol, a branch diff or a PR. The result goes from code → components → policy cards → related people, past incidents and files that change together, and marks each link as "statically confirmed", "string match" or "inferred from history", plus **what the analysis could not see** (dynamic calls, configuration, database triggers).
6. **Confirm**: a person marks claims right, wrong (with a reason) or "unknown" (which becomes a question). A confirmed claim returns to "needs recheck" automatically when its evidence code changes. Open questions are gathered into a list to ask a senior colleague.
7. **Learn**: confirmed policy and term cards can be sent to a spaced-repetition review tool (`atlas export-cards`).

## 3. Knowledge model

Everything is a **card**; a card consists of sentence-level **claims**; each claim has zero or more pieces of **evidence**. Grades are computed per claim, and a card's grade is the lowest of its claims (conservative).

- **Card kinds**: `system`, `policy`, `decision`, `term`, `tacit`, `question`. People-and-ownership and risk-zone statistics (ownership share, hotspots, change coupling, single-owner files, hotfix history, test gaps) are computed by `internal/history` and shown on the component screen rather than as cards.
- **Origin**: `extracted` (deterministic), `narrated` (LLM) or `human`.
- **Evidence kinds**: `code_span`, `commit`, `pr`, `pr_comment`, `issue`, `issue_comment`, `doc_section`, `slack_thread`, `metric`, `human`. Each has a locator a person can open (repository, path, lines, commit, symbol, PR number, issue key, document and heading, Slack channel and thread), a quote (after masking), and an anchor used to detect change: a hash of the normalized token sequence (whitespace and comments removed), the symbol path and the content version.

### Evidence grade (per claim, computed deterministically)

| Grade | Condition (all machine-judged) |
|---|---|
| `code` — confirmed by code | the evidence includes a `code_span`, and every number, identifier and quoted string literal in the claim is present in that code span |
| `doc` — matches documents | no code evidence, or the literal check failed, but a document, ticket or PR quote contains the claim's literals and the sources do not contradict each other |
| `inferred` | there is evidence, but the claim is an interpretation the literal check cannot confirm (a link, a reason, a risk judgment), or it rests on a metric |
| `unknown` | zero verified evidence — the claim is not emitted; it becomes a `question` card instead |

The grade comes from the kind of evidence and the result of the mechanical check, never from the model's self-confidence. A **conflict** flag marks claims whose evidence disagrees (a document says 30 minutes, the code says 60); conflicts are shown, not hidden. Human confirmation does not raise the grade: grade (kind of evidence) and review status (the person) are two separate axes.

### Review status and expiry

`unreviewed → confirmed | rejected | asked`; `confirmed → needs_recheck → confirmed | rejected`; any state → `orphaned` when the evidence disappears. After every snapshot a **re-anchor** job runs:

- code evidence: the same symbol is looked up in the new snapshot and its span hash recomputed. Same hash → only line numbers are updated (moving a file or shifting lines does not invalidate). Symbol present but hash different → confirmed claims become `needs_recheck` and the old and new spans are stored as a diff. Symbol gone → look for a similar span in the same file, otherwise `orphaned`.
- document, ticket and PR evidence: if the version changed and the quote is no longer in the new text, the claim becomes `needs_recheck`.

## 4. Collection and analysis pipeline

```
connectors → normalize + mask → deterministic analysis → link chains → candidates → LLM narration (optional) → citation check + grade → store → re-anchor
```

Every analysis result belongs to a snapshot (the repository's `HEAD` commit), which makes runs reproducible. Raw items are stored (masked) and analysis re-reads them, so fixing analysis logic never needs a re-fetch. All connectors are **read-only**; a write API is never used.

- **Connectors**: local git (read-only git commands only), GitHub (PRs, issues; Enterprise via `base_url`), Bitbucket Cloud, Jira, Confluence, Notion, Slack, plus token-less variants that read through this machine's Claude connectors (`*-claude`) or `gh` login (`github-gh`). Each has an incremental cursor and respects rate limits.
- **Static analysis** (TS/JS first, including Vue and TSX; the same interface for other languages later): files, symbols, imports (resolved through tsconfig paths, `package.json` exports and submodule paths), calls, routes, outgoing HTTP calls, DB tables, config keys. Rule packs ([RULE-PACKS.md](RULE-PACKS.md)) teach the extractor framework conventions without code changes. Edges carry their certainty: `import` and resolved calls are confirmed; same-name-only calls and URL string matches are weaker. The analysis lists **what it cannot see**: dynamic `import()` with variables, `obj[key]()` calls, event-bus strings, DI string tokens, configuration-based routes, DB triggers and queue consumers.
- **History analysis**: change frequency, ownership share over a recent window, knowledge islands (one person owns almost everything) and knowledge loss (most owners inactive), change coupling (files that change together, with support and confidence thresholds), hotspots (frequency × complexity), hotfix history, and test gaps. All of these are `metric` evidence with the window recorded. In a shallow clone the boundary commit (its parents were not fetched) looks like it adds every file; it is kept without its files, so it is not counted as a change, and the repository is marked `history_shallow` — the map and the CLI say the history signals are partial, or not computed when nothing else is there.
- **Policy candidates** (deterministic; the LLM only phrases them): named business constants and enums, comparison conditions whose branch throws, returns a changed value or assigns a state, validation schemas (zod, yup, class-validator, joi, column constraints), state transitions, error and notice messages, permission guards, test names, and date or time rules. Signals sharing a symbol or constant are grouped into one candidate, scored deterministically, and noise (logging, UI layout numbers) is excluded by rule. Only candidates with a condition and an outcome (refuse, allow, error, a state transition, a bounded input check, a rule-like message, a named business constant, or something a document states) become cards; identity checks (`id == ROOT_ID`), bare state assignments, caught-error type branches, programmer errors (`TypeError`, `assert`) and enum-only checks do not. Top 20 cards on the public demo, judged by a person [measured]: [POLICY-TOP20.md](../demo/POLICY-TOP20.md).
- **Matching against documents and tickets**: link chains (issue keys in commits, branches and PR titles; PR ↔ merge commit; URLs in documents and Slack) are built deterministically. A policy candidate's literals are searched in an FTS5 index of documents and tickets: the same value found means a `doc` evidence is added, a different number near the same term means a `conflict` candidate, and a rule that exists only in a document becomes an "implementation not confirmed" question.

## 5. LLM use, prompt contract and citation verification

**Principles.** Facts (what is where, which value) are produced deterministically by the pipeline above. The LLM only narrates, summarizes and suggests links **inside a given evidence pack**. The model never chooses files: atlas builds the pack by search (FTS5 plus graph neighbours), and the model may cite only the pack's evidence ids (`E1`…). A **term bridge** (`internal/terms`) widens a question's words into code names — term cards, explanations found in documents (`word (identifier)`), a built-in dictionary, and identifier spellings (camelCase, snake_case, kebab-case) — for search only; the answer sentences are untouched.

**Providers** share one `Router` interface: `claudecli` (local Claude CLI), `anthropic` (API key), and `none` (the default). Output is structured JSON; API providers use structured outputs, the CLI provider uses JSON output with schema validation and one retry.

**Usage points.** L1 filter raw material for decisions and policies; L2 phrase policy candidates; L3 summarize decision reasons from a link chain; L4 narrate components and flows; L5 propose term correspondences; L6 question answering over an evidence pack; L7 explain impact; L8 polish questions for a senior colleague; L9 narrate user journeys; L10 draft business areas. Each point can be switched off separately, has daily call and cost caps, and uses a model tier suited to it.

**Output language.** Every prompt is one English template with an output-language slot and a few per-language fragments (examples, length limits, Korean politeness rules). The language is `ATLAS_OUTPUT_LANG`, then the workspace setting `output.language`; a new workspace gets the CLI language (`--lang`, `ATLAS_LANG`, the locale; English by default). Citation checks do not depend on the language.

**Prompt contract** (common to all points): speak only within the given evidence; one fact per sentence, each with at least one evidence id; never invent numbers, identifiers, periods or names that are not in the evidence — put them in `unknowns` as questions instead; when evidence disagrees, write both and mark a conflict; write a "why" only when the evidence says why; never assign grades (the system computes them).

**Citation verification** (local, deterministic, must pass before anything is shown). For each sentence:

1. every cited evidence id must exist in this pack (unknown ids are removed);
2. the evidence location must really exist in the database (the file in that snapshot with a line range inside the file; the PR number, issue key or document id);
3. **literal check**: numbers (with units normalized), code identifiers, quoted strings, issue keys and PR numbers in the sentence must all appear in the cited quotes;
4. if the model supplies a `quote`, it must exist in the evidence text as a normalized substring (only differences that do not change a fact are tolerated: markdown emphasis, curly quotes, masking markers, ellipses between fragments of at least three characters, and similar);
5. the grade is computed by the rules above; a sentence left with no evidence is dropped and moved to `unknowns`;
6. the raw output and a per-sentence pass/removal reason are recorded (`llm_outputs`, `verify_log`).

Because of this step, switching to a weaker model cannot make an unsupported fact appear. It does not catch "evidence is right but the interpretation is wrong", which is why people judge evidence accuracy (see [EVAL.md](EVAL.md)).

## 6. Security and data boundaries

Tokens live in the OS keychain or a sealed file; secrets and personal data are masked twice (at collection and again just before sending); the default LLM provider is off, and `none` means zero network calls apart from the connectors you attached; every outbound call is logged; the standalone server listens on `127.0.0.1` only. The details are in [SECURITY.md](../SECURITY.md). Using atlas on company material is subject to **your company's security policy first**.

## 7. Run modes

- **Standalone** (the default): one Go binary with the web UI embedded, SQLite per workspace, listening on `127.0.0.1`.
- **Host app mode** (optional, Witems): a container that receives summaries or a read-only copy from the standalone edition and serves the same UI inside the host. It does not collect anything itself. See section 6 of [ARCHITECTURE.md](ARCHITECTURE.md) and, in Korean, [HOST-MODE.md](HOST-MODE.md).
- **MCP**: `atlas mcp` exposes the map, impact and rules to coding agents read-only ([MCP.md](MCP.md)).

