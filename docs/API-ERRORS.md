# API error codes

[한국어](API-ERRORS.ko.md)

Every error of the atlas HTTP API has the same shape. The standalone app serves it under `/v1`. The optional host app mode ([HOST-MODE.md](HOST-MODE.md)) serves the same shape under `/apps-api/atlas/v1`.

```json
{"error": {"code": "PAUSED", "message": "the workspace is paused: resume it before collecting"}}
```

An error that has a value to put in a sentence adds `params`: `{"error": {"code": "NOT_GIT_REPO", "message": "…: /x/y", "params": {"path": "/x/y"}}}`.

- **`code` is the contract.** The UI picks its sentence by `code` (translation lives in the UI). Codes are only added, never changed.
- **`message` is English, for developers and logs.** Do not show it as is. The exceptions are the codes in [Messages that are still Korean](#messages-that-are-still-korean).
- **`params`** (optional, a map of string values): the values the UI puts into the sentence of a `code` — a path, an environment variable name. They fill the `{path}` and `{name}` slots of the UI dictionary. The raw error (git, the OS) stays in the server log only.
- Some responses carry one more field next to `error`: `lines` for `INVALID_ITEMS` (the reason per line), `preview` for `CONSENT_REQUIRED` (the preview address).
- The ask stream (`POST …/ask`, server-sent events): a failure before the first event is an HTTP error of the shape above; a failure after it is an `event: error` with `{code, message}`.
- Unknown paths and methods under `/v1` have the same shape (`ROUTE_NOT_FOUND`, `METHOD_NOT_ALLOWED`).
- Implementation: `internal/http/errors.go` (`writeError` picks the code from the status and from known domain errors). The host app mode (in-house build, not in this repository) has its own `writeError` and so does its receiver of full copies. The web client reads it in `web/src/shared/api/client.ts` (`errorFromBody`, `errorFromText`) and `describeError` picks the sentence: a code's own text first, then a rule per status.

## Words used below

| Word | Meaning |
|---|---|
| workspace | One atlas knowledge base: its repositories, sources and cards, in one SQLite file. |
| collect | Reading the sources (git snapshots, pulls from connectors), then analysing the code. "Collect now" in the UI runs both. |
| core flow | The areas shown as the main flow of the product map; at most 10. |
| golden set | The questions with known answers atlas is evaluated on (`atlas eval`). |
| consent | The one-time agreement to send masked evidence to an AI provider. Nothing is sent without it. |
| host app mode | An optional mode where atlas runs inside a self-hosted shell (called Witems) that only receives summaries or read-only copies. Not part of the public binary. See [HOST-MODE.md](HOST-MODE.md). |
| Mac link | In host app mode, the revocable token with which the standalone app on a Mac uploads to the host. |
| review-card export | Sending confirmed cards to an external review-card app (`punisher`), or as a JSON or CSV file when no address is set. In-house build only; see [ARCHITECTURE.md](ARCHITECTURE.md). |

## Common codes (chosen by status)

When nothing more specific is known, `writeError` picks the code from the status. The message is the error's own text (usually an English validation sentence, for example `format must be md`).

| Code | Status | Meaning |
|---|---|---|
| `BAD_REQUEST` | 400 | A value is wrong (a query parameter or a body field). |
| `INVALID_BODY` | 400 | The JSON body could not be read. |
| `FORBIDDEN` | 403 | Refused, and no more specific code applies. |
| `NOT_FOUND` | 404 | The target (a card, a run, a question…) does not exist. |
| `ROUTE_NOT_FOUND` | 404 | No such path under `/v1`. |
| `METHOD_NOT_ALLOWED` | 405 | The path does not take this method. |
| `CONFLICT` | 409 | Not possible in the current state (already saved…). |
| `PAYLOAD_TOO_LARGE` | 413 | The body or file is too large. |
| `UNPROCESSABLE` | 422 | The input cannot be processed. |
| `UPSTREAM_FAILED` | 502 | An outside service failed (the AI provider, or the review-card app in the in-house build). |
| `UNAVAILABLE` | 503 | Temporarily not available. |
| `INTERNAL` | 500 | A server error; the cause is only in the log. |

## Standalone app (`internal/http`)

| Code | Status | Meaning | UI text (English) |
|---|---|---|---|
| `WORKSPACE_NOT_FOUND` | 404 | No workspace with this id or name. | the rule for status 404 |
| `COLLECT_BUSY` | 409 | The workspace is already collecting (`POST …/collect/now`). | This workspace is already collecting |
| `CORE_FLOW_FULL` | 400 | The core flow already has 10 areas (`PATCH …/areas/{id}` band core, `PUT …/areas/flow`). | The main flow holds up to 10 areas — move one to helping work first |
| `INVALID_SETTINGS` | 400 | A setting is wrong (an excluded path, a repository role). | the message (Korean, see below) |
| `LLM_REQUIRED` | 400 | Drafting golden-set questions needs a provider and the consent. | Choose a provider and agree to outbound sending in Settings first |
| `INVALID_ITEMS` | 400 | Importing questions: some lines are wrong, so nothing was added (`lines` has the reasons). | Some items are not valid, so nothing was added |
| `STANDALONE_ONLY` | 403 | The workspace is a copy received from a Mac: describing or editing journeys must be done on the Mac. | This request runs in the Mac standalone app. … |
| `GEN_NO_STEPS` | 502 | No journey explanation step with evidence could be made. | Couldn't make the AI answer: no explanation step with evidence came out |
| `CONSENT_REQUIRED` | 409 | Consent to send data out is needed (`preview` has the preview address). | the rule for status 409 (the message) |
| `LLM_DISABLED` | 409 | The AI provider is off. The message is `AI is off: …`; the library's own text (`llm: disabled (provider none)`) is not sent out. | AI is off. Turn it on in Settings > AI first. |
| `NOT_GIT_REPO` | 400 | Adding a folder: it does not exist or is not a git repository (`params.path`; git's own text stays in the log). | Can't find this folder, or it is not a git repository: {path} |
| `ENV_VAR_EMPTY` | 400 | An external source: the named environment variable is empty or not set (`params.name`). | The environment variable {name} is empty or not set. Set a value, then restart atlas. |
| `BUDGET_EXCEEDED` | 429 | The daily limit of AI calls or cost is used up. | the rule for status 429 |
| `EGRESS_REFUSED` | 422 | Not sent: the masking rules or the size limit refused it. | the status rule |
| `GEN_UNAVAILABLE` | 503 | The AI provider cannot be reached. | the rule for status 503 |
| `GEN_FAILED` | 502 | The AI call failed. | the rule for status 502 |
| `NO_EXTRACT` | 400 | Impact analysis: no code has been read yet. | the message (Korean, see below) |
| `BAD_INPUT` | 400 | Impact analysis: the input could not be resolved to code. | the message (Korean, see below) |
| `ANALYZE_FAILED` | — | An impact analysis run failed (`run.errorCode`; not an error response). | `run.errorMessage` |

### Only in the in-house build

These codes exist only in builds made with the Go tags `witems` or `punisher` (`make build-internal`). The public binary has no such routes — `make check-public` checks this — so it answers those paths with `ROUTE_NOT_FOUND`.

| Code | Status | Tag | Meaning |
|---|---|---|---|
| `PUBLISH_BUSY` | 409 | `witems` | The workspace is already being uploaded to the host (`POST …/publish/full`). |
| `MAC_LINK_MISSING` | 400 | `witems` | The Mac link settings (`collector.json`) do not exist; run `atlas collector --setup`. |
| `MAC_LINK_DISCONNECTED` | 400 | `witems` | The Mac link was disconnected. |
| `HINT_DISMISS_ONLY` | 400 | `witems` | A dismissed notice does not come back (`PUT /witems-link/hint` takes only `{"dismissed":true}`). |
| `EXPORT_NO_TARGET` | 409 | `punisher` | No address for the review-card app; use the copy export (`GET …/export/cards?format=json|csv`). |
| `EXPORT_NOT_ELIGIBLE` | 422 | `punisher` | The card cannot be exported; only confirmed policy and term cards (and decision cards, if set) are sent. |

## Host app mode (in-house build)

Only in the in-house build (tag `witems`); see [HOST-MODE.md](HOST-MODE.md).

| Code | Status | Meaning |
|---|---|---|
| `UNAUTHORIZED` | 401 | Sign-in is needed, or the internal token is wrong. |
| `COLLECTOR_TOKEN` | 401 | The Mac link token is missing or revoked (the Mac's `atlas collector` receives this). |
| `FORBIDDEN_ORIGIN` | 403 | An origin that is not allowed. |
| `OWNER_ONLY` | 403 | Only the owner account may do this. |
| `AUTH_UNAVAILABLE` | 503 | The sign-in or the token could not be checked. |
| `STANDALONE_ONLY` | 403 | The host does not collect or judge golden sets; do that on the Mac. |
| `READ_ONLY` | 409 | A read-only workspace received as a summary. |
| `FULL_COPY_READ_ONLY` | 403 | A full copy uploaded by a Mac is not changed on the server. |
| `NO_REPOSITORY` | 403 | The server holds no repository, so diff and PR input are not possible; in Witems ask the Mac with `POST /v1/impact-requests`. |
| `NOT_FULL_COPY` | 409 | Impact request (`POST /v1/impact-requests`, Witems only): the workspace is not a full copy from the Mac. |
| `REQUEST_OVER` | 409 | The impact request is already over (the Mac sent a stage or result again). |
| `PAUSED` | 409 | The workspace is paused. |
| `INVALID_PLAN` | 400 | The collection plan input is wrong. |
| `INVALID_BUNDLE` | 400 | The summary bundle is wrong. |
| `OUT_OF_ORDER` · `NOT_PUBLISHED` | 409 | The summary bundles arrived in the wrong order. |
| `INVALID_UPLOAD` · `HASH_MISMATCH` · `CHUNK_HASH_MISMATCH` | 400 | The full-copy upload is wrong. |
| `VERIFYING` · `INCOMPLETE` · `SCHEMA_NEWER` | 409 | The upload is being verified / chunks are missing / the copy's schema is newer than the server's. |
| `DISK_FULL` | 507 | The server disk is full. |
| `NOT_FOUND` · `PAYLOAD_TOO_LARGE` · `INVALID_BODY` · `INTERNAL` | — | Same as the common codes above. |

## Messages that are still Korean

These messages are not English yet, because each line names the path or value that is wrong and the UI shows that sentence as it is. A later step splits them into `params` (for example `{"path": "…"}`) and lets the UI dictionary build the sentence.

| Code | Where | Why it stays |
|---|---|---|
| `BAD_INPUT` · `NO_EXTRACT` | `internal/impact` `DescribeError` (`errorMessage`) | The impact analysis screen's own sentence; the error response and `run.errorMessage` carry the same one. |
| `INVALID_PLAN` | the in-house build's plan check | Says which repository or source is wrong and why. |
| `INVALID_SETTINGS` | `internal/filerole` `ErrBadSettings` (Settings › Noise, on save) | Says which excluded path or role is wrong. |
| `BUDGET_EXCEEDED` | `internal/egress` | Today's usage and the limit as numbers. |
| some `CONFLICT` · `NOT_FOUND` | `internal/export`, `internal/collector` (a settings file path) and other domain errors | They use the same sentence as the CLI; they move with the CLI catalog. |

## Screen text that is not an error

Server-made screen text — the Today cards (`today-cards`), the first-use guide (`today_setup.go`), the impact analysis `errorMessage`, the exported Markdown — is left as it is for now, and part of it is still Korean. Unlike an error response these are bodies, so a `code` cannot translate them; they are decided when the UI dictionary takes them in.

## Relation to the CLI

The CLI (`atlas …`) prints from the `internal/i18n` catalog: English by default, Korean on request (`--lang`, then `ATLAS_LANG`, then the locale `LC_ALL`, `LC_MESSAGES`, `LANG`, then English). When the Mac's `atlas collector` receives a host-mode error it prints the `code` and `message` as they are (`internal/collector` `Client.do`).
