# Demo — the map, journeys and policy cards on public repositories

[한국어](README.ko.md)

Scripts that show atlas without any company code. They clone three public TypeScript repositories at pinned commits, with their history up to those commits, and put them in one workspace. The history is what the risk signals (hotfixes, owners, co-change) and the people read; a depth-1 clone would show one commit adding every file, which atlas leaves out and marks as a shallow clone.
Nothing from the cloned repositories is run (no `npm install`, postinstall or build) — atlas only reads the files.

| Name | Source | License | Size (GitHub `size`) | Clone (with history) | Pinned commit | What it shows |
|---|---|---|---|---|---|---|
| nest-admin | https://github.com/buqiyuan/nest-admin | MIT | 1,477 KB | 3.6 MB (99 commits) | `5b549e540d52` (2026-11-02) | Nest controller routes · TypeORM entities · permission and validation rules |
| vue3-antdv-admin | https://github.com/buqiyuan/vue3-antdv-admin | MIT | 5,638 KB | 7.6 MB (225 commits) | `6a112f4a47f8` (2026-11-26) | Vue Router screens → API calls → nest-admin (the same author's paired front end) |
| saas-starter | https://github.com/nextjs/saas-starter | MIT | 403 KB | 1.0 MB (107 commits) | `6e33e58b1e55` (2025-12-11) | Next.js · drizzle tables · team and plan rules |

Full commit hashes: [`repos.tsv`](repos.tsv).

## Run it

```sh
export ATLAS=atlas DEMO_DIR=/tmp/atlas-demo   # data goes to $DEMO_DIR/data — your real data folder is not used
demo/fetch.sh      # clone the pinned commits with their history (about 12 MB, 5 s) → $DEMO_DIR/repos
demo/run.sh        # ws create → source add-git → sync → extract → graph → policy (times in $DEMO_DIR/logs/times.tsv)
demo/narrate.sh    # (optional) a few policy sentences, flow narrations and journey explanations with this machine's AI provider — records egress consent
atlas --data-dir "$DEMO_DIR/data" --port 47391   # open the UI
```

`run.sh` runs the steps one by one to time them. The same result in one command: `atlas --data-dir "$DEMO_DIR/data" init "$DEMO_DIR/repos" --name demo`.

## Results [measured]

Conditions: main `01caf6a` (2026-12-01), Apple M5 Pro, an empty data folder and a temporary `HOME`, the pinned commits above, LLM provider `none`, `ATLAS_LANG=en`, two runs (the counts were the same in both).

| Repository | Files (snapshot) | Code files | Routes | HTTP calls (linked to an API) | Tables | DB edges | Components |
|---|---|---|---|---|---|---|---|
| nest-admin | 274 | 242 | 93 | 1 (1) | 15 | 165 | 17 |
| vue3-antdv-admin | 455 | 350 | 30 (screens) | 94 (92) | 0 | 0 | 19 |
| saas-starter | 55 | 42 | 12 | 5 (5) | 5 | 46 | 5 |

- Whole workspace: 41 components · 5 area candidates (system, account, netdisk, storage, todos) · 57 user journeys (screen → API call → nest-admin handler → table) · 143 policy candidates → 68 policy cards and 3 question cards.
- Policy cards, top 20: **19 / 20 are business rules** (independent judgment r9, 2026-12-01: ✓ 19 · △ 1 · ✗ 0; 16 with the doubtful ones taken out). The implementer gives the list only; a reviewer who did not build it judges. Input length and format checks do not count. The list, the titles as the UI shows them, the judging rules and the history are in [POLICY-TOP20.md](POLICY-TOP20.md).
- Time of `atlas init` on the three repositories (no network, LLM provider `none`) depends on whether it is the first run:
  - **First run** with a newly built binary and a new `HOME`: 6.9 s in total, 4.8 s of it collection [measured by an independent reviewer on the public export of main `73cc3a4`, 2026-12-01, empty Go/npm caches — not re-timed here].
  - **Second run**: 2.9 s [same reviewer, same session].
  - An earlier run on main `01caf6a` (Apple M5 Pro) took 1.9 s with an empty data folder and a temporary `HOME`; whether the binary was newly built is not recorded (a first run of a new binary being slower is a [hypothesis]). Expect about 3–7 s.
  - With the history (this `fetch.sh`) against a depth-1 clone, the same binary on the same machine while other work ran (load average 14–21): 3.6–4.4 s against 3.9–4.6 s, two runs each [measured, 2026-12-01] — reading the history adds no visible time. The counts above are the same with both.

  With `run.sh`, `sync` took 2.1–2.4 s (it also runs the extract → map → policy chain it queues); the separate `extract` 0.5–0.7 s, `graph` 0.3–0.4 s and `policy` 0.7–0.9 s after it re-run on unchanged input.
- AI (optional, `claudecli`, 6 targets each for L2 and L4 + 1 journey), measured earlier on main `eef3aaf`: 5 calls · 7,841 input / 5,297 output tokens (L2, L4) · about $0.085 [estimate] · about 45 s. Not re-measured for this run.

What is not seen: 29 places in vue3-antdv-admin and 8 in nest-admin are reported as "not visible" (dynamic URLs, dynamic imports and similar), not guessed.

## Impact recall [measured]

How often the impact analysis finds what really changed together: for each of the latest 20 merged pull requests of the three repositories (7 · 7 · 6), atlas is given only the PR's most-changed code file and we count how many of the PR's other changed code files it lists. Run it yourself with [`recall.sh`](recall.sh) (needs a token that can read public repositories; it pulls pull requests and issues from GitHub, read-only).

Conditions: main `bd44728` (2026-12-01), Apple M5 Pro, an empty data folder and a temporary `HOME`, the pinned commits above cloned with full history, 277 pull requests pulled (94 linked to a local merge commit), impact defaults (depth 2), co-change from the year of commits before each PR's merge (the PR itself excluded), LLM provider `none`, two runs (the same both times).

| Check | Result |
|---|---|
| Recall@20 — another changed file in the first 20 ranked files | **47.4%** (45 / 95) · precision@20 12.1% |
| Recall@10 | 33.7% (32 / 95) · precision@10 16.1% |
| Recall, whole result | 54.7% (52 / 95) · precision 8.2% · median 31 result files |

Read it as: of the files a real PR also had to change, about half show up in the first 20 files atlas suggests. Small sample (20 PRs, 95 files), and it holds for these repositories only, not as a general figure.

## Screens

| Feature list | Feature page (how it works) | Feature page (if you change it) |
|---|---|---|
| ![Feature list](screenshots/1-features.jpg) | ![How it works](screenshots/2-feature-page.jpg) | ![If you change it](screenshots/3-if-you-change-it.jpg) |

Screenshots: this demo workspace only (the three public repositories above), English UI, 1120 × 578 (dark theme, cropped from a 1280-wide window), LLM provider `none` (so "Describe in business words (AI)" and the AI group and name buttons are not used). The third shows the result of *What if I change this?* for `GET /api/team`.
