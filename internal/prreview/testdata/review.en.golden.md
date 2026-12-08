<!-- atlas-review-pr -->
## atlas change review

`origin/main`…`0123456789` · files changed: 5 (code: 3) · business rules touched: 2 · people to ask: 2 · missing tests: 2 · changed conditions with no rule card: 1

### Business rules touched

- **confirmed** 환불은 결제 금액을 넘을 수 없어요 @​pay-team \[link\](http://x) &lt;b&gt; — `src/pay/pay.controller.ts#PayController.refund` (code that uses the change) [code evidence · evidence anchor]
- **unreviewed candidate** rule candidate read from code · card `01CARDEXTR` — `src/pay/refund.service.ts#RefundService.refund` (on the changed lines) [code evidence · evidence anchor]
- 1 rejected or orphaned cards left out.
- On the changed lines, with no rule card yet:
  - `src/pay/refund.service.ts#RefundService.refund` line 12 — a permission or role check [code map]

### Impact scope

- Changed — files: 5 · symbols: 1 · files in the code map: 3
- Code that uses the change — places: 1 · files outside the change: 1 (through imports, calls, HTTP, DB)
- Link basis: static 1
- Components: api · pay
- Files that often change together: 1 [history estimate]
- Look at first:
  - `api/src/pay/pay.controller.ts` [static graph · history estimate]
  - `api/src/pay/receipt.ts` [shared-use estimate]

### Who to ask

- Kim — 3 affected files, mean ownership 62% [history ownership · 365d]
- Lee \`x\` — 2 recent commits on the changed files [recent commits]

### Missing tests

- Changed code files: 3 · with their test changed too: 1 · test files changed: 1
- `src/pay/new.ts` — no test file by name [name rule]
- `src/pay/refund.service.ts` — has tests `src/pay/refund.service.spec.ts` but they did not change [name rule · no test reaches it in the static graph either]

### What this review could not see

- The code map was read at `aaaaaaaaaa`, not at head — new code may be missing
- 1 changed code files outside the code map (impact not traced)
- Static analysis limits: route\_dynamic\_path 1
- DB triggers, queue consumers, env-driven behaviour and external webhooks are never visible

<sub>atlas v0.0.0-test · deterministic result from the code map and git history, no LLM · no source code is quoted (titles of candidates read from code are code too, so they are left out) · [ ] is what each item rests on</sub>
