import { useLocation, useNavigate } from "react-router-dom";
import { vi } from "vitest";
import type { Card, JudgeItem, QueueItem, ReviewBoard } from "@/src/shared/api/knowledge";

export interface ApiCall {
  method: string;
  url: URL;
  body: unknown;
}

export interface Reply {
  status?: number;
  body?: unknown;
  text?: string;
}

type Handler = (call: ApiCall) => Reply | Promise<Reply>;

/** fetch 모의: "METHOD /v1/경로"(질의문자열 제외) → 본문 객체 또는 call 을 받는 함수(비동기 가능). 없는 경로는 404. */
export function stubApi(routes: Record<string, Handler | object>): ApiCall[] {
  const calls: ApiCall[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://atlas.test");
    const call: ApiCall = { method: init?.method ?? "GET", url, body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    const route = routes[`${call.method} ${url.pathname}`];
    if (route === undefined) { return new Response(JSON.stringify({ error: "not found" }), { status: 404 }); }
    const reply: Reply = typeof route === "function" ? await (route as Handler)(call) : { body: route };
    if (reply.text !== undefined) { return new Response(reply.text, { status: reply.status ?? 200 }); }
    return new Response(JSON.stringify(reply.body ?? null), { status: reply.status ?? 200, headers: { "Content-Type": "application/json" } });
  }));
  return calls;
}

/** 지금 주소(경로+질의)를 보여 주는 탐침 — 주소 반영을 확인한다. */
export function Where() {
  const { pathname, search } = useLocation();
  return <output data-testid="where">{`${pathname}${search}`}</output>;
}

/** 브라우저 뒤로가기(history -1) — 상세를 push 로 열었는지 본다. */
export function Back() {
  const navigate = useNavigate();
  return <button type="button" data-testid="history-back" onClick={() => navigate(-1)}>history back</button>;
}

export const WS = { id: "ws1", name: "Acme Shop", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };

const base = { body: {}, origin: "extracted", snapshotGroup: "a1b2c3d4e5", createdAt: "2026-11-25T00:00:00Z", updatedAt: "2026-11-25T00:00:00Z" };

export const POLICY: Card = { ...base, id: "c1", kind: "policy", title: "세션 만료", grade: "code", status: "unreviewed", conflict: false };
export const TERM: Card = { ...base, id: "c2", kind: "term", title: "세션", grade: "doc", status: "confirmed", conflict: true };

export const POLICY_DETAIL: Card = {
  ...POLICY,
  claims: [{
    id: "cl1", cardId: "c1", ord: 0, text: "`SESSION_TTL` 값은 30 이다.", grade: "code", status: "unreviewed", conflict: false,
    evidence: [{
      evidence: { id: "e1", kind: "code_span", state: "live", quote: "export const SESSION_TTL = 30;", locator: { repo: "auth", path: "src/session.ts", startLine: 3, endLine: 3, commit: "abcdef1234" } },
      verify: { literals: [{ kind: "ident", text: "SESSION_TTL", norm: "SESSION_TTL", found: true }, { kind: "number", text: "30", norm: "30", found: true }], matched: ["SESSION_TTL", "30"], missing: [], ok: true },
    }, {
      evidence: { id: "e2", kind: "doc_section", state: "live", quote: "세션은 60분", locator: { docId: "위키", heading: "세션", url: "https://wiki.example/s" } },
      verify: { literals: [{ kind: "number", text: "30", norm: "30", found: false }], matched: [], missing: ["30"], otherNumbers: ["60"], ok: false },
    }],
  }],
};

export const RECHECK: QueueItem = {
  tab: "recheck",
  card: { id: "c1", kind: "policy", title: "세션 만료", grade: "code", status: "needs_recheck", updatedAt: "2026-11-25T00:00:00Z" },
  claim: { id: "cl1", ord: 0, text: "`SESSION_TTL` 값은 30 이다.", grade: "code", status: "needs_recheck" },
  recheck: { eventId: 1, reason: "span_changed", beforeRef: "auth:src/session.ts:3-3@abc", afterRef: "auth:src/session.ts:3-3@def", diff: "- export const SESSION_TTL = 30;\n+ export const SESSION_TTL = 60;", createdAt: "2026-11-25T01:00:00Z" },
};

export const QUESTION: QueueItem = {
  tab: "questions",
  card: { id: "q1", kind: "question", title: "야간 할증 기준 시각은?", grade: "unknown", status: "unreviewed", updatedAt: "2026-11-25T00:00:00Z" },
  question: { from: "card", question: "야간 할증 기준 시각은?", why: "근거 없는 주장", suggestedPeople: ["김선임"], locations: [{ kind: "code_span", label: "auth/src/a.ts:1-2@abc" }], blocked: 1, createdAt: "2026-11-25T00:00:00Z" },
};

export const CONFLICT: QueueItem = {
  tab: "conflicts",
  card: { id: "c3", kind: "policy", title: "환원 처리", grade: "doc", status: "unreviewed", updatedAt: "2026-11-25T00:00:00Z" },
  claim: { id: "cl9", ord: 0, text: "환원은 한 곳에서 해요.", grade: "doc", status: "unreviewed" },
  conflicts: [{ location: { kind: "doc_section", label: "위키 › 환원" }, quote: "환원은 포인트 서비스 한 곳", matched: [], missing: ["2"], otherNumbers: ["1"] }],
};

/** 물어봄 주장에서 온 질문(답 붙여넣기 가능) */
export const ASKED: QueueItem = {
  tab: "questions",
  card: { id: "c1", kind: "policy", title: "세션 만료", grade: "code", status: "asked", updatedAt: "2026-11-25T00:00:00Z" },
  claim: { id: "cl1", ord: 0, text: "`SESSION_TTL` 값은 30 이다.", grade: "code", status: "asked" },
  question: { from: "asked", question: "`SESSION_TTL` 값은 30 이다.", why: "판정 중 물어봄", suggestedPeople: ["이도윤"], locations: [], blocked: 0, createdAt: "2026-11-25T00:00:00Z" },
};

export const QUESTIONS_MD = "# 선임에게 물을 질문 (1개)\n\n1. **야간 할증 기준 시각은?**\n";

export const COUNTS = { counts: { recheck: 2, conflicts: 1, rules: 3, terms: 1, questions: 1, unreviewed: 4, total: 7, auto: { fact: 5, quote: 2, test: 1, total: 8 } }, badge: 3 };

const cardRef = (id: string, title: string, status: Card["status"] = "unreviewed") => ({ id, kind: "policy" as const, title, grade: "code" as const, status, updatedAt: "2026-11-25T00:00:00Z" });

/** 판단 행: 근거 어긋남(PR 근거 떼기 추천) */
export const J_CONFLICT: JudgeItem = {
  section: "conflict", card: cardRef("c3", "환원 처리"), claimIds: ["cl9"], tag: "근거 어긋남", title: "광고 문자는 아침 8시 전에 보내지 않아요", titleFrom: "summary",
  area: "고객 관리", repo: "orbit-web", kind: "stale_doc", rules: 1, whyLabel: "왜 봐야 하나", why: "이 문서는 폐기된 문서 폴더에 있어요.",
  evidence: [
    { evidenceId: "e1", label: "코드", quote: "export const AD_MIN_HOUR_24 = 8", code: true, where: "orbit-web · features/crm/schedule.ts:27" },
    { evidenceId: "e2", label: "문서", quote: "정보통신망법 제50조 제1항", code: false, missing: "‘8’ 없음", where: "orbit-specs · 폐기된 문서 › crm/policy.md:85" },
  ],
  actions: [
    { id: "detach", label: "문서 근거 떼기", primary: true, detach: [{ claimId: "cl9", evidenceId: "e2" }], done: "문서 근거를 뗐어요" },
    { id: "both", label: "둘 다 맞아요", verdict: "confirmed", done: "둘 다 맞다고 했어요" },
    { id: "code_wrong", label: "코드가 틀렸어요", menu: true, verdict: "rejected", note: "코드가 틀렸어요", done: "코드가 틀렸다고 했어요" },
    { id: "open", label: "카드 열기", menu: true, href: "/knowledge?tab=review&card=c3" },
  ],
  href: "/knowledge?tab=review&card=c3",
};

/** 판단 행: 새 규칙(주장 2개에 함께) */
export const J_RULE: JudgeItem = {
  section: "rule", card: cardRef("c1", "세션 만료"), claimIds: ["cl1", "cl2"], title: "세션은 30분 뒤 끝나요", titleFrom: "title", area: "인증", repo: "auth",
  file: "auth · src/session.ts", rules: 2, whyLabel: "사용자에게는", why: "‘세션이 만료되었습니다’ 오류로 보여요",
  evidence: [{ evidenceId: "e1", label: "코드", quote: "export const SESSION_TTL = 30;", code: true, where: "auth · src/session.ts:3" }],
  actions: [
    { id: "confirm", label: "맞아요", verdict: "confirmed", done: "맞다고 했어요" },
    { id: "reject", label: "틀려요", verdict: "rejected", done: "틀리다고 했어요" },
    { id: "fix", label: "고쳐서 맞아요", menu: true, href: "/knowledge?tab=review&card=c1" },
    { id: "later", label: "나중에", menu: true, done: "나중에 보기로 했어요" },
  ],
  href: "/knowledge?tab=review&card=c1",
};

export const J_TERM: JudgeItem = {
  section: "term", card: { ...cardRef("c2", "용어 후보: 세션 ↔ session"), kind: "term" }, claimIds: ["cl5"], title: "세션 ↔ session", titleFrom: "title", rules: 1,
  why: "문서 12곳에서 함께 나와요", evidence: [],
  actions: [{ id: "confirm", label: "같은 말이에요", verdict: "confirmed", done: "같은 말이라고 했어요" }, { id: "reject", label: "아니에요", verdict: "rejected", done: "다른 말이라고 했어요" }],
  href: "/knowledge?tab=review&card=c2",
};

/** GET …/review — 숫자는 COUNTS 와 같은 셈(total 3) */
export const BOARD: ReviewBoard = {
  counts: { conflicts: 1, recheck: 0, rules: 1, terms: 1, unreviewed: 2, questions: 1, total: 3, auto: { fact: 1513, quote: 447, test: 299, total: 2259 } },
  sections: [
    { kind: "conflict", title: "근거 어긋남", desc: "같은 규칙인데 근거끼리 말이 달라요", count: 1, groups: [{ key: "conflict", label: "근거 어긋남", count: 1, items: [J_CONFLICT] }] },
    { kind: "changed", title: "근거 바뀜", desc: "사람이 확인한 규칙의 근거 코드·문서가 바뀌었어요", count: 0, groups: [] },
    { kind: "rule", title: "새 규칙", desc: "코드에서 뽑았고 아직 아무도 안 봤어요", count: 1, groups: [{ key: "auth:src/session.ts", label: "auth · src/session.ts", area: "인증", count: 1, items: [J_RULE] }] },
    { kind: "term", title: "용어 짝", desc: "문서 말과 코드 이름이 같은 뜻인지", count: 1, groups: [{ key: "term", label: "용어 짝", count: 1, items: [J_TERM] }] },
  ],
  auto: [
    { form: "fact", label: "컴포넌트 사실", example: "이 컴포넌트는 코드 파일 n개 …", count: 1513 },
    { form: "quote", label: "문구 인용", example: "오류 문구: '…'", count: 447 },
    { form: "test", label: "테스트 이름", example: "테스트: '…'", count: 299 },
  ],
};
