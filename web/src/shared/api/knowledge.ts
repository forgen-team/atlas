/** Response shapes of internal/http/cards.go and internal/http/review.go (design §4.1·§4.2·§4.4·§4.5). */
export type CardKind = "system" | "policy" | "decision" | "term" | "tacit" | "question";
export type Grade = "code" | "doc" | "inferred" | "unknown";
/** auto_confirmed: 코드로 확인됨(자동, atlas.md §9-2) — 기계가 확인해 맞는지 볼 것에서 뺀 주장. 근거가 바뀌면 needs_recheck 로 돌아온다. */
export type ReviewStatus = "unreviewed" | "confirmed" | "rejected" | "asked" | "needs_recheck" | "orphaned" | "auto_confirmed";
/** 주장 성격(claims.form): 컴포넌트 사실 · 문구 인용 · 테스트 이름 · 조건·값 규칙 · 용어 짝 */
export type ClaimForm = "fact" | "quote" | "test" | "rule" | "term";
/** undo: 직전 판정(승인·버림·물어볼 것에 넣기)을 되돌린다 — 주장은 그 판정 전 상태로 돌아간다. */
export type Verdict = "confirmed" | "rejected" | "asked" | "unsure" | "undo";

export interface Locator {
  repo?: string;
  path?: string;
  startLine?: number;
  endLine?: number;
  commit?: string;
  symbol?: string;
  prNumber?: number;
  issueKey?: string;
  docId?: string;
  heading?: string;
  channel?: string;
  url?: string;
}

export interface Evidence {
  id: string;
  kind: string;
  locator: Locator;
  quote: string;
  state: "live" | "moved" | "changed" | "orphaned";
  /** 어디서 나온 근거인가 — "search" 는 서버가 코드 색인을 검색한 결과 */
  derivedFrom?: string;
}

export interface LiteralCheck {
  kind: string;
  text: string;
  norm: string;
  found: boolean;
}

export interface Verification {
  literals: LiteralCheck[] | null;
  matched: string[] | null;
  missing: string[] | null;
  otherNumbers?: string[] | null;
  ok: boolean;
}

export interface ClaimEvidence {
  evidence: Evidence;
  verify: Verification;
}

export interface Claim {
  id: string;
  cardId: string;
  ord: number;
  text: string;
  grade: Grade;
  status: ReviewStatus;
  form?: ClaimForm;
  unseen?: string;
  conflict: boolean;
  /** 고쳐서 승인 전 원래 문장(고친 적 없으면 없음) */
  originalText?: string;
  /** 직전 판정을 되돌릴 수 있음(verdict undo) */
  undoable?: boolean;
  evidence?: ClaimEvidence[] | null;
}

export interface Card {
  id: string;
  kind: CardKind;
  title: string;
  /** 업무 말 요약(서술이 쓴 한 문장, 없으면 비어 있음) */
  summary?: string;
  /** 카드 상세(GET …/cards/{id})만: 맞는지 볼 것·오늘과 같은 업무 말 제목(summary → 오류 문구 → PlainTitle) */
  headline?: string;
  /** headline 을 어디서 왔나: summary | message | title */
  headlineFrom?: string;
  /** 업무 영역(있을 때만) */
  areaId?: string;
  body: Record<string, unknown> | null;
  grade: Grade;
  status: ReviewStatus;
  conflict: boolean;
  origin: string;
  snapshotGroup: string;
  createdAt: string;
  updatedAt: string;
  claims?: Claim[] | null;
}

export interface RelatedLink {
  id: number;
  rel: string;
  method: string;
  outgoing: boolean;
  otherKind: string;
  otherId: string;
  otherTitle?: string;
}

export type ReviewTab = "recheck" | "conflicts" | "questions" | "unreviewed";

export interface Location {
  kind: string;
  label: string;
  url?: string;
}

export interface QueueItem {
  tab: ReviewTab;
  card: { id: string; kind: CardKind; title: string; grade: Grade; status: ReviewStatus; updatedAt: string };
  claim?: { id: string; ord: number; text: string; grade: Grade; status: ReviewStatus };
  recheck?: { eventId: number; reason: string; beforeRef?: string; afterRef?: string; diff?: string; createdAt: string };
  conflicts?: Array<{ location: Location; quote: string; matched: string[] | null; missing: string[] | null; otherNumbers?: string[] | null }>;
  question?: { from: "card" | "asked"; question: string; why: string; suggestedPeople: string[]; locations: Location[]; blocked: number; createdAt: string };
  /** 근거 바뀜·근거 어긋남·새 규칙: 업무 말 제목 · 무엇이 어긋났나(두 근거 / 이전 → 지금 / 근거 종류) · 왜 · 고를 판정 */
  explain?: { title: string; what: string; why: string; action: string };
}

/** 맞는지 볼 것 숫자(서버 review.Counts — 오늘·지식 탭·셸이 모두 이 한 셈을 쓴다). 카드 단위, 한 카드는 한 묶음에만. */
export interface ReviewCounts {
  conflicts: number;
  recheck: number;
  rules: number;
  terms: number;
  /** = rules + terms(옛 읽는 쪽 호환) */
  unreviewed: number;
  questions: number;
  /** 맞는지 볼 것 = conflicts + recheck + rules + terms */
  total: number;
  /** 자동으로 확인해 뺀 문장 수(주장 단위) */
  auto: { fact: number; quote: number; test: number; total: number };
  /** 근거 정리: 낱말 하나만 겹친(관계없는) 문서 근거가 붙은 카드 수 — 근거 어긋남으로 치지 않고, 새 규칙 행 ⋯ 에서 뗀다(옛 서버는 없음) */
  unrelated?: number;
}

/** 맞는지 볼 것 묶음(atlas.md §9-4 순서): 근거 어긋남 · 근거 바뀜 · 새 규칙 · 용어 짝 */
export type ReviewSection = "conflict" | "changed" | "rule" | "term";

export interface DetachTarget {
  claimId: string;
  evidenceId: string;
}

/** 판단 행의 동작 하나 — verdict(주장마다) · detach(떼기) · href(카드 열기) · 셋 다 없으면 접기만(나중에). done = 접힌 줄 글. */
export interface JudgeAction {
  id: string;
  label: string;
  primary?: boolean;
  menu?: boolean;
  verdict?: Verdict;
  note?: string;
  detach?: DetachTarget[];
  href?: string;
  done?: string;
}

export interface JudgeEvidence {
  evidenceId?: string;
  /** 코드 · 문서 · PR · 티켓 · 이전 · 지금 … */
  label: string;
  quote: string;
  code: boolean;
  /** 근거 어긋남의 빠진 값("‘8’ 없음") */
  missing?: string;
  where: string;
  url?: string;
}

/** 판단 행(atlas.md §9-3): 머리 + 근거 ≤ 2 + 왜 한 줄 + 동작. 판정은 claimIds 전부에 간다. */
export interface JudgeItem {
  section: ReviewSection;
  card: { id: string; kind: CardKind; title: string; grade: Grade; status: ReviewStatus; updatedAt: string };
  claimIds: string[];
  tag?: string;
  title: string;
  titleFrom: "summary" | "message" | "title";
  area?: string;
  repo?: string;
  file?: string;
  kind?: "word_only" | "value_missing" | "value_differs" | "stale_doc";
  evidence: JudgeEvidence[];
  whyLabel?: string;
  why: string;
  rules: number;
  actions?: JudgeAction[] | null;
  href: string;
}

export interface ReviewGroup {
  key: string;
  label: string;
  area?: string;
  count: number;
  items: JudgeItem[];
}

export interface ReviewBoardSection {
  kind: ReviewSection;
  title: string;
  desc: string;
  count: number;
  groups: ReviewGroup[];
}

export interface AutoRow {
  form: ClaimForm;
  label: string;
  example: string;
  count: number;
}

/** GET …/review?group=file|area */
export interface ReviewBoard {
  counts: ReviewCounts;
  sections: ReviewBoardSection[];
  auto: AutoRow[];
}

/** 규칙 바뀜 카드 하나의 지금 상태(internal/review/digest.go). */
export type RuleChangeState = "recheck" | "auto_rechecked" | "reconfirmed" | "rejected" | "orphaned";

/** 근거가 바뀐 한 번(재확인 사건): 이전 → 지금 한 줄, 어디, 바꾼 커밋·PR·작성자. */
export interface RuleChange {
  claimId: string;
  claim: string;
  reason: string;
  why: string;
  what: string;
  where?: string;
  url?: string;
  commit?: { sha?: string; title?: string; author?: string; at?: string; pr?: number };
  at: string;
}

export interface RuleChangeItem {
  cardId: string;
  kind: string;
  /** 업무 말 제목(review.Headline) */
  title: string;
  area?: string;
  was: "confirmed" | "auto_confirmed";
  wasLabel: string;
  state: RuleChangeState;
  stateLabel: string;
  lastAt: string;
  changes: RuleChange[];
}

/** GET …/rule-changes?week=YYYY-MM-DD — 한 주(작업 공간 시간대의 월요일부터). */
export interface RuleDigest {
  week: string;
  from: string;
  to: string;
  timeZone: string;
  prev: string;
  next?: string;
  current: boolean;
  count: number;
  changes: number;
  recheck: number;
  autoRechecked: number;
  items: RuleChangeItem[];
}

/** 카드 상세 머리 제목 — 서버 headline(맞는지 볼 것·오늘과 같은 문장), 없으면 summary, 그다음 원래 제목. */
export function cardHeadline(card: Pick<Card, "headline" | "summary" | "title">): string {
  return card.headline?.trim() || card.summary?.trim() || card.title;
}
