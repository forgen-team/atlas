<!-- atlas-review-pr -->
## atlas change review

`main`…`feature` · files changed: 2 (code: 2) · business rules touched: 1 · people to ask: 1 · missing tests: 2 · changed conditions with no rule card: 1

### Business rules touched

- **unreviewed candidate** rule candidate read from code · 카드 `ID` — `src/pay.ts#refund` (on the changed lines) [code evidence · evidence anchor]
- On the changed lines, with no rule card yet:
  - `src/fee.ts#FEE_RATE` line 1 — a rule candidate with no card yet [code map]

### Impact scope

- Changed — files: 2 · symbols: 2 · files in the code map: 2
- Code that uses the change — places: 2 · files outside the change: 1 (through imports, calls, HTTP, DB)
- Link basis: static 2
- Components: shop · src (own files)
- Look at first:
  - `shop/src/pay.spec.ts` [static graph]
  - `shop/src/controller.ts` [static graph]

### Who to ask

- Kim — 3 affected files, mean ownership 100% [history ownership · 90d]

### Missing tests

- Changed code files: 2 · with their test changed too: 0 · test files changed: 0
- `src/fee.ts` — no test file by name [name rule · no test reaches it in the static graph either]
- `src/pay.ts` — has tests `src/pay.spec.ts` but they did not change [name rule]

### What this review could not see

- DB triggers, queue consumers, env-driven behaviour and external webhooks are never visible

<sub>atlas dev · deterministic result from the code map and git history, no LLM · no source code is quoted (titles of candidates read from code are code too, so they are left out) · [ ] is what each item rests on</sub>
