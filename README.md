# atlas

[한국어](README.ko.md)

Feed atlas the repositories, PRs, issues, wiki pages and Slack threads of a company you just joined, and it builds a company knowledge map — system map, policies, decision history, ownership, risk zones, terms and open questions — **with evidence**. Every claim carries verified evidence links and an evidence grade (confirmed by code / matches documents / inferred / unknown); what it cannot support it states as "unknown → a question to ask a person".

- Design: [docs/DESIGN.md](docs/DESIGN.md) · Architecture: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Release: [docs/RELEASE.md](docs/RELEASE.md) · Security: [SECURITY.md](SECURITY.md) · Evaluation: [docs/EVAL.md](docs/EVAL.md) · Host app mode: [docs/HOST-MODE.md](docs/HOST-MODE.md)

It runs standalone (Go + SQLite + web UI, Mac first). Optionally it can also run as an app inside a self-hosted host shell that receives only summaries — most users can ignore this ([docs/HOST-MODE.md](docs/HOST-MODE.md)).

Some code comments are in Korean.

## Install

On macOS (Apple silicon or Intel):

```sh
brew install forgen-team/tap/atlas
atlas -version
```

Use the full name `forgen-team/tap/atlas`: homebrew-core has an unrelated formula called `atlas` (atlasgo.io), and both install `bin/atlas`. Without Homebrew, download `atlas-v<version>-darwin-arm64.tar.gz` (Apple silicon) or `atlas-v<version>-darwin-amd64.tar.gz` (Intel) from [Releases](https://github.com/forgen-team/atlas/releases), unpack it and put `atlas` in a folder on your PATH. On Linux, download `atlas-v<version>-linux-amd64.tar.gz` or `atlas-v<version>-linux-arm64.tar.gz` from the same page (the sha256 of every archive is in `checksums.txt`).

The binaries are not signed or notarized by Apple. The Homebrew cask removes the macOS quarantine flag when it installs (and says so in its install message), so `atlas` runs right away. Only a tarball downloaded in a browser is blocked on first run; allow it once, in either of two ways: run `xattr -d com.apple.quarantine ./atlas` on the unpacked file, or run it once, open System Settings → Privacy & Security, click **Open Anyway** next to the `atlas` message under Security, and run it again.

### Build from source

Building from source needs:

- Go 1.26 or newer (`go.mod`). Pure Go (modernc SQLite, tree-sitter WASM, no CGO), so it cross-compiles.
- Node.js 22 or newer with npm — only to build the embedded UI (`make web`). The design packages (`@forgen-team/*`, formerly `@wooo-jin/*`) are vendored in `web/vendor/` until they are on the public npm registry — no registry token is needed.
- git, for the repositories you add.
- macOS for `make build` (it joins the two architectures with `lipo`). On Linux use `make linux`.
- Optional: the [Claude Code CLI](https://claude.com/claude-code) (`claude`), logged in — used by the `claudecli` LLM provider and the Claude-connected sources (`*-claude`). Without it atlas still works with the provider off (`none`).

```sh
cd atlas                         # the folder you cloned or unpacked
make build                       # dist/atlas — universal macOS binary with the UI embedded (1–2 minutes the first time)
export PATH="$PWD/dist:$PATH"    # put atlas on your PATH — add this line to your shell profile, or copy dist/atlas into a folder already on PATH
atlas -version
```

The first `make build` took 80 s and 103 s in two independent runs on an Apple Silicon Mac with empty Go and npm caches, downloads included [measured]; the demo fetch and `atlas init` below took about 10 seconds more. Later builds reuse the caches and are faster.

Other targets: `make linux` (dist/atlas-linux-amd64, -arm64) · `make test` (go vet + go test + UI typecheck, lint, vitest).

## Quick start (standalone)

See it on public code first — the demo clones three public TypeScript repositories at pinned commits, with their history (about 12 MB; nothing from them is run, [demo/](demo/README.md)):

```sh
DEMO_DIR=/tmp/atlas-demo demo/fetch.sh            # → /tmp/atlas-demo/repos
atlas init /tmp/atlas-demo/repos --name demo      # map, user journeys and policy candidates in seconds, then the UI opens in the browser
```

Then on your own code:

```sh
atlas init ~/work            # repos under the folder → workspace "work" → collect → read code → map → policy candidates, then atlas serves the UI and opens it in the browser (--no-open: prints the command and address instead)
```

It reads local folders only — no network, no LLM. Run it again and finished steps are skipped. `--name NAME` (workspace name, default the folder name) · `--exclude PATTERN` (repository name or path under the folder, repeatable) · `--no-open` (print the address instead of opening the UI — for CI and scripts). Step by step:

```sh
atlas ws create acme                                  # a workspace (one file in the data folder)
atlas source add-git acme ~/work/web-app ~/work/api-server
atlas sync acme                                       # snapshots (+ git history analysis)
atlas extract acme                                    # symbols, imports, calls, routes, DB tables
atlas graph acme                                      # components and system cards
atlas policy acme --cards 30                          # policy candidates → cards
atlas                                                 # UI: http://127.0.0.1:4720
```

In the UI start from the feature list → open a feature page (how it works, the rules to watch) → *If you change it* shows what is affected and who to tell → ask anything from the bar at the top. From the CLI:

```sh
atlas ask acme "Where is the payment amount calculated?" --no-llm   # evidence pack only (nothing sent out)
atlas impact acme --symbol api-server:src/pay/service.ts#calcPayment --predict "PayPage"
```

Attach PRs, issues, wikis and Slack with `atlas source add <workspace> <kind> --config '<json>' --token-env VAR` and fetch them with `atlas pull` (all read-only, masked before storing). All commands: `atlas -h`.

**Language.** The CLI, the help text, API errors, the screens and AI output are English by default and Korean on a Korean locale (`--lang ko`, `ATLAS_LANG=ko`); the screens follow the language of the server that serves them. Text that comes from your code (messages, comments, names) is shown as written. Details under [Where the data lives](#where-the-data-lives).

| Kind | What it fetches | Auth |
|---|---|---|
| `bitbucket` | Bitbucket Cloud PRs, comments, approvers, merge commits | e-mail + API token |
| `github` | GitHub PRs (author, reviewers, merged or not, merge commit, changed files, review comments, issues they close) and issues (assignees, labels, comments, closed). GitHub Enterprise via `base_url` | token (`--token-env GITHUB_TOKEN` or the keychain) |
| `jira` · `confluence` | Jira issues, comments, status transitions; Confluence pages | e-mail + API token |
| `slack` · `notion` | messages and threads of chosen channels; shared pages | token |
| `*-claude` (jira, confluence, slack, notion, bitbucket) | same as above | no token — read through this Mac's Claude connectors |
| `github-gh` | same as `github` | no token — this Mac's `gh` login |

Example: `atlas source add acme github --config '{"repos":["acme/api"]}' --token-env GITHUB_TOKEN` (empty `repos` is filled from the git folders' origins). There is no GitLab or Linear connector.

## Demo

Scripts that fetch three public MIT repositories (nest-admin · vue3-antdv-admin · saas-starter) at pinned commits and build the map, journeys and policy cards, with measured results: [`demo/`](demo/README.md).

Accuracy on that demo [measured, no LLM, conditions in [`demo/`](demo/README.md#results-measured)]:

- Policy cards: 19 of the top 20 are business rules, judged by a reviewer who did not build them ([list](demo/POLICY-TOP20.md)).
- Impact recall@20: 47.4% (45 / 95) — for the latest 20 merged PRs, the share of the other files each PR changed that appear in the first 20 files atlas ranks ([how it is measured](demo/README.md#impact-recall-measured)).

![The feature list](demo/screenshots/1-features.jpg)

![A feature page: how it works](demo/screenshots/2-feature-page.jpg)

![A feature page: if you change it](demo/screenshots/3-if-you-change-it.jpg)

Screenshots of the demo workspace above (three public repositories; nothing else).

## What it reads

Static analysis of TypeScript and JavaScript (`.ts`, `.tsx`, `.mts`, `.cts`, `.js`, `.jsx`, `.mjs`, `.cjs`, and the script of `.vue` files) with tree-sitter, plus Prisma schema files. Frameworks and libraries are handled by rule packs — the built-in ones are below; you can add your own without rebuilding ([docs/RULE-PACKS.md](docs/RULE-PACKS.md)).

| Area | Built in |
|---|---|
| Server routes | Express, Fastify, Hono, Koa (`node-server`) · NestJS controllers (`nestjs`) · Next.js app and pages routers (`nextjs`) · Nuxt pages and Nitro server routes (`nuxt`) |
| Screens | Vue Router and React Router route records (`client-routers`), Next.js and Nuxt pages |
| Outgoing HTTP | axios, ky, ofetch / `$fetch`, `fetch`, Nuxt `useFetch`, SWR, hook clients (`http-clients`) · `request(url, { method })` wrappers such as `@umijs/openapi` and umi-request (`openapi-request`) |
| Database | Drizzle (`drizzle`) · TypeORM entities and repositories (`typeorm`) · Prisma schema and client (`prisma-schema`, `prisma-client`) · Kysely-style string table builders (`kysely`) |
| Policy candidates | conditions, guards, permission checks, validation decorators, constants, state transitions and tests in any of the code above (no LLM) |

Files in other languages (Go, Python, Java, …) are kept in the snapshot but not analyzed yet — no symbols, routes or calls come from them.

## Screens

The UI has two tabs, **Features** and **Change impact**, plus settings. Start at the feature list, open a feature, change something and see what it touches, and ask in plain words from the bar at the top. To ask what a change would break — with or without a branch or PR attached — use Change impact.

| Screen | Address | What it does |
|---|---|---|
| Features | `/` | the list of features — what a user can do, such as saving an order or signing in — with changes in the last 90 days, who to tell and how many things to watch out for. Find a feature by name, group them by work (optionally with AI), and ask anything from the bar above. On a new install: a first-run guide |
| Feature page | `/features/<name>` | **How it works** (in business words, and the call flow in code: screen → API → service → database), **If you change it** (the data it writes and reads, the screens and features it affects, people to tell, and *What if I change this?* for an API or a screen), **Rules to watch** (the rules in this feature's code, where each is checked, whether a test covers it) and **Where the code is** (APIs, files, tables) |
| Answer | `/answers/<id>` | the answer to a question: evidence pack → verified answer, "my guess" first if you want one, save an answer as a card |
| Change impact | `/impact` | ask in plain words in one box: "What do you change, and how? What do you want to know?". Optionally [Attach a PR] (search the collected PRs) or [Attach a branch] (repository → changed side and base; an empty base means the repository's default branch, origin/HEAD → main → master), and "my prediction" first if you want one. With nothing attached, atlas finds the related features and code from the question. An attached target stays in this tab after you ask and come back, until you detach it. Recent questions below (a branch that changed only docs or settings shows "No code change") |
| Question thread | `/impact/threads/<id>` | progress (find targets → analyze impact → answer; in a Witems copy an attached branch or PR goes through the Mac: received → analyze → upload), the targets found (feature name first, ✕ on each to leave it out and analyze again), **Features this change touches**, the answer (where it reaches · problem points · tests to check · whom to ask, evidence numbers on every sentence), a link to the full result, and **Ask a follow-up** ("leave out payments") that answers again on the same analysis. A follow-up that says "leave out …" or "only …" drops or keeps those targets and analyzes again (a turn re-analyzed this way or with ✕ is titled "Left out … and analyzed again"). Answers are in the question's language. Without AI: the targets, the impact analysis and its gist (how many places and the top few, untested places, whom to ask, rules involved), plus the actual reason (no provider · off by an environment variable · 'Impact explanation' off · no consent · daily limit) and a link to that setting. A branch that changed only docs or settings ends as "No code change", not a failure |
| Impact result | `/impact/runs/<id>` | **Features this change touches** (per feature: a link to its page, the places affected, rules to watch → that feature's `#watch`, tests, where the code is → `#code`), then the full result (graph, lists, people to ask, what was not seen). Analyze again · Copy result. Opened from a thread, Back returns to that question |
| Settings | `/settings` | hub. Collect `/settings/collect` (connections and collection status, delete workspace) · Noise `/settings/noise` · AI and outbound `/settings/ai` (LLM provider, caps, outbound rules and log) |

`⌘K` opens the command palette: features, change impact, rules and settings by name. The older addresses (`/ask`, `/map…`, `/knowledge`, `/today`, `/code…`) still work: they redirect to the feature page that holds that code or card, or to `/`. The old `/impact?run=<id>` goes to `/impact/runs/<id>`.

## Where the data lives

- Data folder: macOS `~/Library/Application Support/Atlas`, elsewhere `~/.local/share/atlas` (`--data-dir`, `ATLAS_DATA_DIR`).
- `atlas.db` = the workspace list, `workspaces/<id>.db` = one workspace (delete it and that company's material is gone), tokens in the keychain or a sealed file ([SECURITY.md](SECURITY.md)).
- Environment: `ATLAS_PORT`, `ATLAS_DATA_DIR`, `ATLAS_OPEN_BROWSER`, `ATLAS_MODE`, `ATLAS_LISTEN`.
- CLI language: `--lang`, then `ATLAS_LANG`, then your locale (`LC_ALL` › `LC_MESSAGES` › `LANG`), then English. A Korean locale prints Korean; `ATLAS_LANG=en` keeps English everywhere (scripts, CI). API error codes: [docs/API-ERRORS.md](docs/API-ERRORS.md).
- LLM environment: `ATLAS_LLM_PROVIDER` (`claudecli`, `anthropic`, `none`) **takes precedence over the workspace setting**. With `none` nothing is sent from any point whatever the workspace saved (ask, narration, automatic journeys — not even queued —, eval, MCP, the host-app copy); an unknown value counts as `none`. Another provider is used instead of the saved one and still needs its own consent. `ATLAS_LLM_PROVIDER_<point>=none` (e.g. `ATLAS_LLM_PROVIDER_L9=none`) turns one point off. Q&A (`L6`) and impact explanation (`L7`) use the Opus model, which costs the most and runs once a provider is on: with the environment variable they are on unless you turn them off (`ATLAS_LLM_PROVIDER_L6=none`, `ATLAS_LLM_PROVIDER_L7=none`), and the consent preview (`atlas llm consent`, Settings › AI & outbound data) names every Opus task that is on. Choosing a provider in Settings (or over the API without a point list) for the first time starts Q&A (`L6`) off and keeps impact explanation (`L7`) on, since it answers the questions on the Change impact screen; switches already saved are not changed. The saved settings stay and apply again once the variable is gone (the settings screen and `atlas llm status` say it is off by the environment). `ATLAS_LLM_CLAUDE_BIN` and `ANTHROPIC_API_KEY` are machine-level knobs.
- AI output language: Settings › AI & outbound data, "AI output language" (`en`, `ko`; workspace setting `output.language`). A new workspace gets the CLI language (English unless `--lang`, `ATLAS_LANG` or the locale says Korean); a workspace made before the setting (no value) stays `ko` as before and keeps its cached narrations. `ATLAS_OUTPUT_LANG` (`en`, `ko`) takes precedence when set (unknown values are ignored). The language is part of the narration and journey cache keys, so changing it re-generates in that language on the next run.

## LLM and consent

- The default provider is **off (`none`)** — the map, card candidates, impact analysis and citation checks work without a model.
- When you turn one on (personal Claude CLI subscription `claudecli` or Anthropic API) you see a preview of what would be sent and must **consent** before the first call (`atlas llm consent`). Only masked evidence packs are sent, and every call is recorded in `egress_log` (`atlas egress`).
- Model answers show only sentences whose citations pass the local check; grades are computed from the evidence, never by the model.

## Use from Claude Code

**The plugin** reviews a change where you write it: which line breaks, what behaved how before and after, what to do — also in repositories you do not have open.

```sh
claude plugin marketplace add forgen-team/atlas
claude plugin install atlas@atlas
```

Then in a repository atlas has indexed: `/atlas:change-impact` (the uncommitted change), `/atlas:change-impact main` (the branch) or `/atlas:change-impact 123` (a pull request). `atlas` has to be on your PATH. The code of other repositories comes from the commit atlas indexed, so sync now and then.

**The MCP server alone**: `atlas mcp` is a local MCP server (stdio, read-only) over this Mac's atlas data, so Claude Code can ask atlas about the scope and impact of a change before making it.

```sh
claude mcp add atlas -- atlas mcp                                   # one workspace
claude mcp add atlas -- atlas mcp --workspace acme                   # pick the default workspace
claude mcp add atlas -- atlas --data-dir /path/to/data mcp          # non-default data folder (--data-dir before mcp)
claude mcp add --scope project atlas -- atlas mcp                   # into the repository's .mcp.json, shared with the team
```

- Tools: `find_code`, `impact` (a file list or a "what I want to do" sentence), `other_repos` (code of other repositories tied to changed lines), `search_code` and `read_code` (the code of every indexed repository), `business_rules` (policy cards and evidence grades), `ask` (answers citing evidence), `journeys` (user journeys). Inputs and outputs: [docs/MCP.md](docs/MCP.md).
- Each answer is one summary line + JSON; long lists keep the top N and the total (default 10, at most 50, 24 KB cap).
- It only reads: workspace databases are opened query_only, without migrations or the job queue, so it can run next to the atlas app. A database older than the binary is refused with a hint to start the app once.
- `ask` uses AI only as the workspace's LLM settings and egress consent allow; otherwise it returns the evidence pack. AI calls are recorded in `egress_log` like the app's (the only write the server makes). Threads are not saved.

## PR review comment

Comments a pull request with the **business rules it touches, its impact scope, people to ask and missing tests**. Deterministic (no LLM): built from the code map and git history, every item tagged with what it rests on (`[static graph]`, `[history ownership]`, `[name rule]`, …).

```sh
atlas review-pr acme --source api-server --base origin/main --head feature/refund   # Markdown
atlas review-pr acme --pr 1501 --format json --lang en                              # branches via gh pr view
```

- No source code in the comment — paths, symbol names, card states and counts only. Policy candidates read from code are named by a code expression, so their titles are left out too; prose titles (written by a person or narrated) are shown unless `--hide-card-titles` (or `ATLAS_REVIEW_HIDE_CARD_TITLES=1`).
- Each rule says whether its evidence is **on the changed lines** or elsewhere in a changed file. Conditions on the changed lines that read like a rule — a permission or role check, an early exit, a rule candidate with no card yet — but that no card covers are listed under the rules, so a permission change shows even before a card exists. With no rule linked, the comment says why (no policy cards yet, changed files outside the code map, or none of the cards points at the change).
- The missing-test count in the headline is the number of files the section lists (name rule; the static graph only adds its basis).
- The comment language follows the CLI language (`--lang`, then `ATLAS_LANG`, then the locale, then English).
- Only `--summary` calls the workspace's AI provider for a citation-checked summary (off by default).
- GitHub Action: copy [`docs/examples/atlas-review.yml`](docs/examples/atlas-review.yml) into `.github/workflows/` and pin the action to a full release tag (the example is pinned to `v0.6.3`; there is no moving tag such as `v0`) or to a commit SHA. At a release tag the runner downloads that release's Linux binary (`atlas-<tag>-linux-<arch>.tar.gz`, checked against `checksums.txt`); at a commit SHA or a branch it builds atlas from source. It then runs `atlas init` → `review-pr` and keeps **one** comment (marked `<!-- atlas-review-pr -->`) up to date on every push. The only write permission is `pull-requests: write` (`contents: read` is for checkout). Fork PRs get a read-only token; the result then stays in the job summary.

## Evaluation

Measure atlas with questions whose answers you know (a 40-question golden set, 8/10/8/6/4/4 by type) from the CLI:

```sh
atlas eval acme import golden.csv
atlas eval acme run --pilot --repeat 2 --no-llm     # 10-question pilot, asked twice (reproducibility), nothing sent out
atlas eval acme metrics <run id>                    # nine metrics + the pass-line table (Markdown)
```

How to write the set, the file formats, the judging criteria and the metric definitions: [docs/EVAL.md](docs/EVAL.md).

## Run modes

```sh
make web && go run ./cmd/atlas                        # standalone (127.0.0.1:4720, a free port if taken)
go run ./cmd/atlas -no-browser -port 4725 -data-dir /tmp/atlas-data
```

## Limits (first version)

- No automatic code changes or PRs. No runtime tracing (APM, logs).
- A workspace is one person ("who collected it is who sees it"); per-source access lists are not synchronized yet.
- Static analysis is TS/JS first (tree-sitter WASM). Dynamic links (events, queues, DI, dynamic imports) are flagged as "not visible", not followed.
- Pass lines and cost figures are estimates, to be adjusted after the first measurement.

## License

[MIT](LICENSE). Changes: [CHANGELOG.md](CHANGELOG.md) · Contributing: [CONTRIBUTING.md](CONTRIBUTING.md) · Security: [SECURITY.md](SECURITY.md) · Code of conduct: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
