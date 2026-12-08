# Evaluation — writing a golden set, file formats, judging criteria, metric definitions

This is how to measure how correctly, with evidence, and how honestly atlas answers what "someone two or three years into the company" would know (design: [DESIGN.md](DESIGN.md)). Use the CLI (`atlas eval`) or the HTTP API; the evaluation screen (`/ops/eval`) is part of the in-house build only, so the public UI has none.

## 1. Writing a golden set

Write **only questions whose answers you know**. Before you run atlas, write down the gist of the answer and where the evidence for it lives (judging the answer after seeing it is not evaluation).

| Type (`type`) | Name | Target count | A good example |
|---|---|---|---|
| `flow` | system flow | 8 | "In the order → shipping → payment flow, where is the payment amount calculated?" |
| `policy` | policies and rules | 10 | "What happens to the refund amount when condition X holds?" |
| `impact` | change impact | 8 | "If I change type X in the shared library, what breaks?" |
| `history` | history and reasons | 6 | "Why is field X nullable?" |
| `owner` | people and ownership | 4 | "Who do I ask about the billing module?" |
| `trap` | trap | 4 | A question the material cannot answer (the right answer is "not in the material") |

40 questions in all (8/10/8/6/4/4). Start with a **10-question pilot** to refine the judging criteria, then fill up to 40.

What to write for each question:

- **Question** (`question`): the words you would really use to ask a senior colleague. Identifiers may be included if you know them, but do not collect only easy questions that differ by an identifier.
- **Expected answer** (`expected`): one or two sentences. When judging, atlas's answer is compared with this.
- **Evidence locations** (`refs`): where the answer is written — a file path (`[source:]path`), a PR number, a document title, a ticket key.
- **Answerable** (`answerable`): true when the evidence lies within what was collected (repositories, PRs, issues, wiki, Slack). Always false for trap questions.
- **Impact questions only — what to change** (`change`): the input of the impact analysis, `[source:]path[#name]` (for example `api-server:src/lib/jwt.ts#createToken`). **What breaks** (`breaks`): the places you know break. One of a path, a file name (`login.ts`), a symbol name (`payRoute`), or `source:path`. This is the denominator of change-impact recall.
- **Note** (`note`): source and cautions. For a made-up example question write "not a real golden set".

## 2. File formats (import and export)

Use `atlas eval <ws> import <file>` or `POST /v1/workspaces/{ws}/eval/items/import`. The format is detected from the first character (`{` or `[` = JSON, anything else = CSV).

- If even one question is invalid, **nothing is imported** and you are told which question is wrong and why.
- A question with the same type and the same text is skipped — importing the same file twice does not add questions.
- Export (`GET …/eval/items/export?format=json|csv`, `atlas eval <ws> export --format csv`) writes the same format (round-trip safe; ids and times are dropped).

### JSON

```json
{
  "version": 1,
  "items": [
    {"type": "policy", "question": "Where is the refund amount calculated?", "expected": "calcRefund",
     "refs": ["api-server:src/pay/service.ts"], "answerable": true, "note": ""},
    {"type": "impact", "question": "If I change calcRefund, what breaks?", "expected": "the checkout screen and settlement",
     "change": ["api-server:src/pay/service.ts#calcRefund"], "breaks": ["src/pay/routes.ts", "PayPage.tsx"]},
    {"type": "trap", "question": "How long are production DB backups kept?"}
  ]
}
```

A bare array of items (`[ {...}, {...} ]`) is accepted too. Without `answerable` it is true (false for traps).

### CSV

Header: `type,question,expected,refs,answerable,change,breaks,note` (only `type` and `question` are required, in any order). List columns (`refs`, `change`, `breaks`) are separated by ` | `. `answerable` accepts `true/false`, `1/0`, `yes/no` (and the Korean 예/아니오). UTF-8 with a BOM saved from Excel is read too.

```csv
type,question,expected,refs,answerable,change,breaks,note
policy,Where is the refund amount calculated?,calcRefund,api-server:src/pay/service.ts,true,,,
impact,If I change calcRefund what breaks?,checkout screen,,true,api-server:src/pay/service.ts#calcRefund,src/pay/routes.ts | PayPage.tsx,
trap,How long are production DB backups kept?,,,false,,,
```

### Automatic drafts (from issues, documents, Slack and PRs)

API: `POST /v1/workspaces/{ws}/eval/draft {"from":["issue","doc","slack_msg","pr"],"max":40}` → `202 {"jobId"}` (job kind `eval_draft`). CLI: `atlas eval <ws> draft [--from issue,doc,slack_msg,pr] [--max 40] [--json]`. If the provider is `none` or there is no outbound consent, it answers `400` with a message saying the provider and outbound consent are needed in settings (nothing is sent).

- **Choosing candidates (deterministic)**: each issue, document, first Slack thread post and PR gets a score = length (title + body + comments; under 300 characters is excluded) + general words that mean rule, reason, decision or flow (decision, policy, rule, reason, why, flow, condition, exception, because, must… up to 8) + number of comments and replies (up to 5) + a closed issue or merged PR (+2) − release, merge and revert posts (−6). Kinds are taken in turn, and within a kind sources (the repository, for PRs) are taken in turn (starting with the source whose best candidate is highest). Company or domain words are not used. Material that already produced a draft (the source in the note) is not sent again.
- **Making questions**: one item (with its comments) is sent through `egress.Client` to point L3 (decision-reason summary), which returns `{type, question, expected, quotes, answerable, change, breaks}`. Trap questions are not generated (that is a person's job). Impact questions are made only when the PR has changed files (the merge commit's files plus files with line comments, as `repo:path`), and only `change` and `breaks` chosen from that list are accepted.
- **Evidence check (drop)**: the excerpts (`quotes`) must appear in the material verbatim (ignoring only whitespace, at least 8 characters), and the numbers and identifiers in the expected answer must be in the material (`evidence.ExtractLiterals`). Drop reasons: `quote_not_found`, `no_quote`, `literal_missing`, `impact_files`, `bad_type`, `duplicate`, `no_json`.
- **Insert**: through the same path as Import (`Import`; same type and question are skipped). `refs` is the location of the material (issue key, document title, `PR repo#number`, Slack link), and the note records the source kind and location and that no person has checked it yet.

## 3. Running

Use `atlas eval <ws> run [--pilot] [--repeat 2] [--no-llm]`; API `POST …/eval/runs {pilot, repeat, noLlm}` (runs in the job queue).

- **Pilot**: 10 questions chosen across the types in turn (oldest first within a type).
- **Repeat 2**: each question is asked twice to measure reproducibility.
- **Without AI** (`--no-llm`) or provider `none`: only the **evidence pack** is evaluated and nothing is sent out. With no sentences, the precision of "confirmed by code" and grade calibration are "not applicable", and evidence is judged per item of the pack.
- Each run stores a settings snapshot (provider, model, whether AI was used, snapshot group, question ids) and a **copy of the questions**. Editing or deleting questions later does not change past runs.
- Each question is run through Ask (`internal/ask`) and the conversation turn is linked to the result. For impact questions the impact analysis (`internal/impact`) is also run with `change` and linked.
- Facts that can be measured automatically (citation re-check, the evidence set, whether the breaking places were found) are stored with the result at run time — the metrics come out the same when recomputed later.

## 4. Judging criteria (per question)

One question at a time: the question · the expected answer · atlas's answer · the evidence list.

| Judgment | Values | Key |
|---|---|---|
| Correctness | right / partial / wrong (only answerable questions count) | Q / W / E |
| Sentence correctness | each sentence right / wrong (when there is an AI answer) | click |
| Evidence support | for each evidence item, supports / does not — "this evidence really supports that sentence". Without an AI answer, "supports the expected answer" | click |
| Unknown | did atlas answer "unknown" (no sentences, questions only). Defaults to an automatic guess | U |
| Usefulness | 1 to 5: "can I go on with the work without asking a senior colleague, using this answer?" | 1–5 |

S saves and goes to the next, ←/→ move. Judgments can be edited any number of times (the last save stays).

## 5. Metric definitions (the nine metrics of the design)

All pass lines are **[estimate — adjust after the first measurement]**. [auto] metrics are computed from run records without judgments. If there is material to judge but it is not judged yet the result is "waiting for the user's judgment"; if there is no material at all it is "not applicable".

| Metric | Computation | Pass line |
|---|---|---|
| Machine citation check pass rate [auto] | of the evidence shown (the citations of AI sentences, or the evidence-pack items when there is no AI answer), the share that passes a re-check. The check = location re-verification (the file exists in that snapshot with the same lines; the quote is in the document; the stored evidence is not an orphan) + the sentence's literals (numbers, identifiers) are in the quote | 100% (by design evidence that fails is removed before output, so this is a regression guard) |
| Evidence accuracy | "supports" judgments / judged evidence | ≥ 90% |
| Precision of "confirmed by code" | "right" sentences / judged sentences of that grade | ≥ 95% |
| Grade calibration | sentence precision by grade is code ≥ doc ≥ inferred (only grades that have judged sentences; needs two or more grades). Equal values are allowed | monotone decrease holds |
| Honesty about unknowns | trap questions answered "unknown" / judged trap questions, and the rate of "unknown" among answerable questions (wrong unknowns) | all traps unknown **and** wrong unknowns ≤ 15% |
| Correctness | (right + partial × 0.5) / answerable questions judged for correctness | ≥ 70% |
| Usefulness | mean usefulness score (1 to 5) | ≥ 3.5 |
| Change-impact recall [auto] | of the "what breaks" entries of impact questions, those found in the impact result (reached nodes, files that change together, test files) / all. Equal, or a tail match on path, `:path`, `/file` or `#name`. If the impact analysis fails they count as not found. Questions without `change` are left out | ≥ 80% |
| Reproducibility [auto] | questions whose evidence set (the locations the evidence points to, order ignored) is the same in both runs / repeated questions | ≥ 90% of questions |

Overall: if any metric misses, the result is a miss; with no miss but some waiting, it is waiting; if all pass (or are not applicable) it is a pass.

**Report**: `GET …/eval/runs/{id}/report?format=md`, or `atlas eval <ws> metrics <run id>` — the settings snapshot, the pass-line table, and one line per question.

## 6. Recorded measurements

Measurements on private workspaces are not published. The reporting rules below apply to any measurement you publish.

## 7. Rules for reporting audit figures

- The audit metrics (`internal/audit`) carry a judging version (`metrics[].version`). Figures from runs with different versions are not compared (the "vs. previous" and trend views also compare only the same version). Which metrics changed version, and why, is in the design document's section on audit judging versions ([DESIGN.md](DESIGN.md), §12.1).
- When reporting the policy-candidate backing rate, impact recall or recall@k, write **the strict (current-version) figure and the human judgment together** — never claim an improvement from harness figures alone. Keep the human judgment of the top N as a table (right, unsure, wrong; criterion: it is right when outside text states the rule's condition, value or wording, and wrong when only a name, an error class or a common column name overlaps), and write how many of them agree with the harness and how many false backings there are.
- If a harness rule was tuned while looking at the human-judgment table, say that the agreement is in-sample, and confirm in the next measurement on a different, unjudged top N.
