# Security policy

atlas collects company code, PRs, issues, wiki pages and Slack threads **onto your own computer** and analyzes them there. Your company's security policy comes first when you point it at company material.

## Reporting a vulnerability

Please report security problems **privately** through GitHub: open the repository's **Security** tab → **Report a vulnerability** (<https://github.com/forgen-team/atlas/security/advisories/new>). Do not open a public issue.

- Never attach real secrets, personal data or company code. Reproduce with fake values (fake keys, `example.com`, made-up names).
- Include the version or commit, the steps to reproduce, and what an attacker could do.
- We aim to acknowledge a report within 7 days and to agree on a fix and disclosure date with you.

Masking misses (a secret or personal datum that was not masked before storage or sending) count as security issues.

## Supported versions

Until 1.0 only the latest release (and `main`) gets fixes.

## What atlas stores and sends, in detail

The sections below are the same content as the Korean [SECURITY.ko.md](SECURITY.ko.md), section for section.

### 1. Token storage

- First choice: the OS keychain (macOS Keychain). The database holds only the keychain item name.
- Without a keychain (containers, host app mode): a sealed file. The value is encrypted with XChaCha20-Poly1305 under a master key (the `ATLAS_MASTER_KEY` environment variable or `<data folder>/master.key`, mode 0600). Keep the master key somewhere other than the database.
- A token passed through the environment (`--token-env`) is stored by name only.
- The raw token never appears in the UI, API, logs or error messages (only the last 4 characters). Tokens travel only in the `Authorization` header; the HTTP clients never log requests or headers.
- Source connections need read access only. Write access is never used.

### 2. Two-stage masking of secrets and personal data

1. **At collection** (before original material or code content is stored in the database): secrets (AWS keys, Slack tokens, JWTs, private key blocks, `password=` / `secret=` assignments, high-entropy strings) become `«SECRET:kind»`, and personal data (national and alien registration numbers, phone numbers, e-mail addresses, card numbers (Luhn), a Korean name next to a birth date, and so on) become `«PII:kind»`. The number of replacements is recorded. Paths excluded by default: `.env*`, `*.pem`, `*.key`, `credentials*`, `secrets*`, `cert/`, `node_modules`, build output, binaries, bulk INSERT dumps.
2. **At sending** (just before an LLM request): the evidence pack to be sent is checked again with the same filter (in case the rules changed after collection), and your "do not send" list (paths, channels, project keys) and the request size cap are applied.

Regression tests use fake secrets and fake national-number samples (done criterion: zero masking misses).

### 3. What goes out, consent, and the record

- The default provider is **off (`none`)**. Nothing goes to an LLM until you turn one on.
- The settings screen shows "what goes out": provider, destination and terms notice, an on/off switch per usage point (L1 to L8), and daily call and cost caps.
- Before the first send you see a **preview** (number of evidence items, estimated tokens and cost, share by source, sample text after masking) and must **consent**. If the provider or destination changes, consent is asked again (`atlas llm consent`).
- Only the **evidence pack (after masking)** needed for the question or narration is sent. The whole repository or the database is never sent.
- Every call is written to `egress_log`: which evidence ids went where, bytes, masking counts, and the sha256 of the body (the body itself is not stored). Browse and export by date on the settings screen or with `atlas egress <workspace> [--csv]`.
- Model output is shown only after its citations are verified locally (sentences with unknown evidence ids or locations, or wrong literals, are dropped).

### 4. `none` mode = zero network

With provider `none`, the LLM router creates neither an HTTP client nor a `claude` process — the only network calls are the source collection (connectors) you connected. A test guarantees this (the per-provider transport is injected and is nil for `none`). Evaluation (`atlas eval … --no-llm`) and `--no-llm` for questions take the same path and send nothing outside.

### 5. Access limits of the standalone edition

- It listens on `127.0.0.1` only. Requests through another host or a proxy (`X-Forwarded-*`, `Forwarded`, `Via`) and browser requests from another origin (`Origin`) are rejected.
- The browser API never returns a raw token.

### 6. Host app mode boundary (optional, off by default)

Background: [docs/HOST-MODE.md](docs/HOST-MODE.md). Skip this section if you run atlas standalone.

- Collection and analysis happen **only in the standalone Mac edition**. The host app does not collect (adding sources, sync and pull return 403).
- The Mac can send in two ways.
  - `atlas publish` (summary): sends **only the claims, grades, evidence locations and short quotes of confirmed cards, and a map summary** — no file contents and no original text (checked by the `internal/publish` tests).
  - `atlas publish --full` (everything): keeps **the whole workspace database, including code and document text (as masked at collection)**, as a read-only copy on the server. This means company code is stored on the host server volume (`atlas_data`) and in its backups — access is the owner's authentication only, and server administrators and volume backups must be treated within the same scope.
- Secrets do not leave in the full copy: before sending, the copy has its `credentials` rows (keychain item names, sealed values, environment variable names), the sources' credential references, the LLM settings' key id and last 4 characters, the egress consent, and the Mac-only sync settings (session credential id) removed, and `secure_delete` overwrites even free pages with zeros (the `internal/fullsync` tests check that no secret string remains in the unpacked bytes). The server cleans the copy once more after receiving it.
- The server copy is read-only (judgments, settings and other writes return 403). LLM calls follow the server's own AI settings, not the Mac's — the Mac's "do not send" list still applies.
- Host mode opens `/v1/` only and checks every request against the shell's `/v1/auth/me`, allowing **the owner account only** (`ATLAS_OWNER_USER_ID`; other accounts get 403). `Origin` is checked.
- When the Mac uploads, it uses a **Mac link token** (`atc_…`, the same rules as chiron collector link tokens) instead of a browser session cookie.
  - The token is created and revoked only by the owner's session in the shell's settings › Mac link. It is shown once when created, and the server stores only its SHA-256 (`collector_tokens`). Creating a new one stops the previous one at once.
  - The token opens upload paths only: `POST /v1/collect/summary`, `POST /v1/collect/full`, `PUT /v1/collect/full/{id}/{n}`, `POST /v1/collect/full/{id}/commit`, `GET /v1/collect/full/{id}`. Requests that carry a browser `Origin` are rejected (so a web page cannot use it), and every other `/v1` path (screens, lists, token API) is owner-session only even when a token is present (`TestGuardCollectorToken`). The shell's nginx passes `Authorization` only for `/v1/collect/`, passes no cookies, and caps the body at 1 MB.
  - On the Mac, `collector.json` is written with mode 0600 in a 0700 folder (loose permissions are fixed), and only https addresses are accepted (the exception is this computer's test server `http://127.0.0.1`). Requests do not follow redirects, so the token cannot be sent to another address, and another address (`--to`) is refused unless it comes with the internal token. The token does not appear in output, errors, run records, the workspace database, the launchd plist or the systemd unit.
  - If a token leaks, revoke it or create a new one in settings › Mac link. A leaked token can only upload (including replacing the full copy); it cannot read.

### 7. Where data lives and how to delete it

- Data folder (default on macOS `~/Library/Application Support/Atlas`): `atlas.db` (the workspace list), `workspaces/<id>.db` (one file per workspace — deleting the file deletes the workspace), `master.key` (when present).
- Deleting a workspace on the settings screen (confirmed by typing its name) removes that workspace's file.
