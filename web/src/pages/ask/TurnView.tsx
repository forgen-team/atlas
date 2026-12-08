import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { ErrorState } from "@wooo-jin/ui";
import { chipLabel, EvidenceOpen, locationLabel } from "@/src/pages/knowledge/EvidenceView";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { evidenceKindLabel, GRADE_ORDER, GRADES } from "@/src/shared/lib/knowledge-labels";
import { CodeQuote } from "@/src/shared/ui/CodeQuote";
import { CandidateBadge, ConflictMark, GradeBadge, isConfirmed } from "@/src/shared/ui/KnowledgeBadges";
import { featureOfRoute, useFeatures } from "@/src/pages/features/api";
import { useFeatureLinks } from "@/src/pages/features/links";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { commitsIn } from "@/src/shared/lib/people";
import { AnswerFlow, hasFlow } from "./AnswerFlow";
import type { Answer, AnswerClaim, ClaimRole, Pack, PackItem, PredictionDiff, Unknown } from "./api";
import type { Phase } from "./useAskStream";

export interface TurnData {
  question: string;
  prediction?: string;
  pack?: Pack;
  claims: AnswerClaim[];
  answer?: Answer | null;
  phase: Phase;
  error?: string;
  cardId?: string;
}

const PHASES: Array<{ id: Exclude<Phase, "done">; label: MessageKey }> = [
  { id: "searching", label: "ask.phase.searching" },
  { id: "writing", label: "ask.phase.writing" },
  { id: "verifying", label: "ask.phase.verifying" },
];

const SOURCE_LABELS: Record<PackItem["source"], MessageKey> = { card: "ask.source.card", symbol: "ask.source.symbol", code: "ask.source.code", item: "ask.source.item", flow: "ask.source.flow", impact: "ask.source.impact" };

/** 사람이 확인하지 않은 카드에서 온 근거인지 */
function fromCandidate(item: PackItem | undefined): boolean {
  return Boolean(item?.cardId) && !isConfirmed(item?.cardStatus);
}

/** 진행 상태: 근거 찾는 중 → 답 쓰는 중 → 검증 중(지금 단계만 강조). */
function Progress({ phase }: { phase: Phase }) {
  const t = useT();
  if (phase === "done") { return null; }
  const at = PHASES.findIndex((p) => p.id === phase);
  return (
    <ol role="status" aria-label={t("ask.progress")} className="flex flex-wrap items-center gap-2 text-xs">
      {PHASES.map((p, i) => (
        <li key={p.id} aria-current={i === at ? "step" : undefined} className={cn(" px-2 py-1", i === at ? "bg-accent-subtle font-medium text-accent-text" : i < at ? "text-fg-secondary" : "text-fg-muted")}>
          {i < at ? "✓ " : ""}{t(p.label)}{i === at ? "…" : ""}
        </li>
      ))}
    </ol>
  );
}

/**
 * 답 문장의 인라인 마크다운: `코드` 와 **강조** 만 그린다(모델 계약이 식별자를 백틱으로 감싼다).
 * 그 밖의 문법은 글자 그대로 둔다 — 근거 대조가 문장 글자를 그대로 보기 때문에 문장을 바꾸지 않는다.
 */
export function InlineText({ text }: { text: string }) {
  const parts = text.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*)/g);
  return (
    <>
      {parts.map((part, i) => {
        if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) {
          return <code key={i} className="break-words bg-canvas-subtle px-1 font-mono text-[0.9em] text-fg">{part.slice(1, -1)}</code>;
        }
        if (part.length > 4 && part.startsWith("**") && part.endsWith("**")) {
          return <strong key={i} className="font-semibold">{part.slice(2, -2)}</strong>;
        }
        return part;
      })}
    </>
  );
}

/** 근거 칩: 코드는 `파일명:줄`, 그 밖은 위치 이름(지식 카드 칩과 같은 규칙 — chipLabel). 저장소·경로·커밋은 툴팁. */
function EvidenceChip({ refId, item, open, onToggle }: { refId: string; item?: PackItem; open: boolean; onToggle: () => void }) {
  const t = useT();
  const label = item ? chipLabel(item.evidence) : refId;
  return (
    <button type="button" aria-expanded={open} aria-label={t(open ? "ask.evidence.close" : "ask.evidence.open", { ref: label })}
      title={item ? `${refId} · ${locationLabel(item.evidence)}` : refId}
      onClick={onToggle}
      className={cn("inline-flex h-6 max-w-full items-center border px-1.5 align-middle font-mono text-xs", focusRing,
        fromCandidate(item) ? "border-dashed" : "",
        open ? "border-accent bg-accent-subtle text-accent-text" : "border-line text-fg-secondary hover:bg-canvas-hover")}>
      <span className="truncate">{label}</span>
    </button>
  );
}

/** 주장 하나: 등급 기호 + 문장(인라인 코드) + 근거 칩(누르면 원문이 그 자리에 펼쳐진다). */
function ClaimLine({ claim, number, pack, lead }: { claim: AnswerClaim; number: number; pack?: Pack; lead?: boolean }) {
  const t = useT();
  const [open, setOpen] = useState<string | null>(null);
  const cited = claim.evidence ?? [];
  const itemOf = (ref: string) => pack?.items?.find((it) => it.ref === ref);
  const item = open ? itemOf(open) : undefined;
  const verify = cited.find((c) => c.ref === open)?.verify;
  const candidate = cited.some((c) => fromCandidate(itemOf(c.ref)));
  // 업무 말 답에서는 파일 위치 칩을 접어 둔다 — [근거 n] 을 누르면 펼친다
  const [chips, setChips] = useState(!lead);
  return (
    <li aria-label={t("ask.claim", { number })} className="flex flex-col gap-2">
      <div className="flex items-start gap-2">
        <span className="flex h-6 w-4 shrink-0 items-center justify-center"><GradeBadge grade={claim.grade} compact /></span>
        <p className={cn("min-w-0 flex-1 text-base text-fg", lead ? "font-medium" : "")}>
          <InlineText text={claim.text} />
          {lead && !chips && cited.length > 0 ? (
            <button type="button" onClick={() => setChips(true)} className={cn("ml-2 align-middle text-xs font-normal text-fg-muted underline-offset-2 hover:underline", focusRing)}>
              {t("ask.claim.show_evidence", { count: cited.length })}
            </button>
          ) : null}
          {chips && (cited.length > 0 || claim.conflict || candidate) ? (
            <span className="ml-2 inline-flex flex-wrap items-center gap-1 align-middle">
              {cited.map((c) => <EvidenceChip key={c.ref} refId={c.ref} item={itemOf(c.ref)} open={open === c.ref} onToggle={() => setOpen((v) => (v === c.ref ? null : c.ref))} />)}
              {claim.conflict ? <ConflictMark /> : null}
              {candidate ? <CandidateBadge label={t("ask.candidate_evidence")} /> : null}
            </span>
          ) : null}
        </p>
      </div>
      {item && verify ? <EvidenceOpen className="pl-6" item={{ evidence: item.evidence, verify }} index={Number(item.ref.slice(1)) - 1} onClose={() => setOpen(null)} /> : null}
    </li>
  );
}

/** 등급 기호 풀이 — 이 답에 나온 등급만. */
function GradeLegend({ claims }: { claims: AnswerClaim[] }) {
  const t = useT();
  const shown = GRADE_ORDER.filter((g) => claims.some((c) => c.grade === g));
  if (shown.length === 0) { return null; }
  return (
    <ul aria-label={t("ask.legend")} className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-fg-secondary">
      {shown.map((g) => <li key={g} className="inline-flex items-center gap-1"><span aria-hidden="true">{GRADES[g].mark}</span>{GRADES[g].label}</li>)}
    </ul>
  );
}

type SectionId = Exclude<ClaimRole, "answer"> | "conflict";

const SECTIONS: Array<{ id: SectionId; title: MessageKey }> = [
  { id: "change", title: "ask.section.change" },
  { id: "check", title: "ask.section.check" },
  { id: "safe", title: "ask.section.safe" },
  { id: "behavior", title: "ask.section.behavior" },
  { id: "condition", title: "ask.section.condition" },
  { id: "conflict", title: "ask.section.conflict" },
  { id: "note", title: "ask.section.note" },
];

interface Numbered { claim: AnswerClaim; number: number }

/** 영향 범위 질문의 곳 구역 — 답 바로 아래 펼쳐 둔다(코드로 보면에 접지 않는다). */
const IMPACT_SECTIONS: ReadonlySet<SectionId> = new Set<SectionId>(["change", "check", "safe"]);

/** 주장을 구역으로: 짧은 답(role answer) · 바꿀 곳·확인할 곳·영향 없는 곳(영향 범위 질문) · 기본 동작 · 조건·예외 · 서로 다른 근거(conflict, 역할과 무관) · 참고. 역할이 없는 옛 답은 null. */
export function groupClaims(claims: AnswerClaim[]): { lead: Numbered[]; sections: Array<{ id: SectionId; items: Numbered[] }> } | null {
  if (!claims.some((c) => c.role)) { return null; }
  const numbered = claims.map((claim, i) => ({ claim, number: i + 1 }));
  const lead = numbered.filter((n) => n.claim.role === "answer");
  const sectionOf = (c: AnswerClaim): SectionId => (c.conflict ? "conflict" : c.role && c.role !== "answer" && c.role !== "behavior" ? c.role : "behavior");
  const rest = numbered.filter((n) => n.claim.role !== "answer");
  return { lead, sections: SECTIONS.map((s) => ({ id: s.id, items: rest.filter((n) => sectionOf(n.claim) === s.id) })).filter((s) => s.items.length > 0) };
}

const headingClass = "text-sm font-semibold text-fg-secondary";

function ClaimList({ items, pack, lead, label }: { items: Numbered[]; pack?: Pack; lead?: boolean; label: string }) {
  return (
    <ol aria-label={label} className="flex flex-col gap-3">
      {items.map((n) => <ClaimLine key={n.number} claim={n.claim} number={n.number} pack={pack} lead={lead} />)}
    </ol>
  );
}

/** 업무 말 답(role answer)이 있는지 — 없으면(옛 답·검증에서 다 빠진 답) 답 맨 위에 다시 묻기 안내. */
export function hasLead(claims: AnswerClaim[]): boolean {
  return (groupClaims(claims)?.lead.length ?? 0) > 0;
}

/** 업무 말 요약이 없는 답: 지금 방식으로 같은 질문을 다시 묻는 길(같은 칸에서 새 답으로). */
function ReaskNote({ question }: { question: string }) {
  const t = useT();
  return (
    <div className="flex flex-wrap items-center gap-3 border-l-2 border-warning bg-canvas-subtle py-3 pl-3 pr-4">
      <p className="text-sm text-fg">{t("ask.reask.note")}</p>
      <AppLink to={`/answers?q=${encodeURIComponent(question)}`} className={cn("text-sm font-semibold text-accent-text underline-offset-2 hover:underline", focusRing)}>
        {t("ask.reask.go")}
      </AppLink>
    </div>
  );
}

/** ① 업무 말 답(role answer): 답 맨 위. 없으면 ReaskNote 가 그 자리에 온다. */
function AnswerLead({ claims, pack }: { claims: AnswerClaim[]; pack?: Pack }) {
  const t = useT();
  const groups = groupClaims(claims);
  if (!groups || groups.lead.length === 0) { return null; }
  return (
    <section aria-label={t("ask.section.answer")} className="flex flex-col gap-2 border-l-2 border-accent bg-canvas-subtle py-3 pl-3 pr-4">
      <h3 className={headingClass}>{t("ask.section.answer")}</h3>
      <ClaimList items={groups.lead} pack={pack} lead label={t("ask.section.answer")} />
    </section>
  );
}

/** ①-2 영향 범위 질문의 곳: 함께 바꿀 곳 · 확인할 곳 · 영향 없는 곳 — 답 바로 아래 펼침. */
function AnswerImpact({ claims, pack }: { claims: AnswerClaim[]; pack?: Pack }) {
  const t = useT();
  const sections = (groupClaims(claims)?.sections ?? []).filter((s) => IMPACT_SECTIONS.has(s.id));
  if (sections.length === 0) { return null; }
  return (
    <div className="flex flex-col gap-4">
      {sections.map((s) => {
        const title = t(SECTIONS.find((x) => x.id === s.id)!.title);
        return (
          <section key={s.id} aria-label={title} className={cn("flex flex-col gap-2 border-l-2 py-1 pl-3", s.id === "check" ? "border-warning" : "border-line")}>
            <h3 className={headingClass}>{title}</h3>
            <ClaimList items={s.items} pack={pack} label={title} />
          </section>
        );
      })}
    </div>
  );
}

/** ④ 코드로 보면: 업무 말 답 뒤의 구역별 주장(코드 이름·근거 칩) — 기본 접힘. 역할이 없는 옛 답은 AnswerLead 가 다 그렸으니 없다. 영향 범위 구역은 AnswerImpact 가 그린다. */
function AnswerCode({ claims, pack }: { claims: AnswerClaim[]; pack?: Pack }) {
  const t = useT();
  const all = groupClaims(claims);
  const groups = all ? { ...all, sections: all.sections.filter((s) => !IMPACT_SECTIONS.has(s.id)) } : null;
  if (!groups) {
    // 역할이 없는 옛 답: 문장을 나눌 수 없으니 통째로 접어 둔다(업무 말 요약 자리는 다시 묻기 안내)
    return (
      <Fold title={t("ask.section.code")} count={claims.length}>
        <ClaimList items={claims.map((claim, i) => ({ claim, number: i + 1 }))} pack={pack} label={t("ask.turn.answer")} />
      </Fold>
    );
  }
  if (groups.sections.length === 0) { return null; }
  return (
    <Fold title={t("ask.section.code")} count={groups.sections.reduce((n, s) => n + s.items.length, 0)}>
      <div className="flex flex-col gap-5">
        {groups.sections.map((s) => {
          const title = t(SECTIONS.find((x) => x.id === s.id)!.title);
          return (
            <section key={s.id} aria-label={title} className="flex flex-col gap-2">
              <h3 className={cn(headingClass, s.id === "conflict" ? "text-danger" : "")}>{title}</h3>
              <ClaimList items={s.items} pack={pack} label={title} />
            </section>
          );
        })}
      </div>
    </Fold>
  );
}

/** 접는 구역: 제목 + 개수, 누르면 펼친다. 코드로 보면·못 본 것·검증에서 빠진 것·근거 묶음이 같은 모양. */
function Fold({ title, count, defaultOpen = false, tone, children }: { title: string; count?: number; defaultOpen?: boolean; tone?: "warning"; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section aria-label={title} className="flex flex-col border-t border-line-subtle">
      <h3>
        <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)}
          className={cn("flex min-h-touch w-full items-center gap-2 text-left text-sm font-semibold hover:bg-canvas-hover", tone === "warning" ? "text-warning" : "text-fg-secondary", focusRing)}>
          <ChevronRight aria-hidden="true" className={cn("size-4 shrink-0 transition-transform", open ? "rotate-90" : "")} />
          <span>{title}</span>
          {count != null ? <span className="font-normal text-fg-muted">{count}</span> : null}
        </button>
      </h3>
      {open ? <div className="pb-3 pl-6">{children}</div> : null}
    </section>
  );
}

/** 근거 묶음의 한 항목(답 없이 보여 줄 때·묶음 전체 보기): 위치 · 출처 · 맞은 말, 누르면 원문. */
function PackRow({ item }: { item: PackItem }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <li className="flex flex-col gap-2 border-t border-line-subtle py-2 first:border-t-0">
      <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)} className={cn("flex min-h-touch flex-wrap items-center gap-x-2 gap-y-1 text-left text-xs", focusRing)}>
        <span className="font-medium text-fg">{item.ref}</span>
        <span className="text-fg-secondary">{evidenceKindLabel(item.evidence.kind)} · {t(SOURCE_LABELS[item.source])}</span>
        <code className="min-w-0 break-all text-fg">{item.label}</code>
        {item.cardTitle ? <span className="text-fg-secondary">{t("ask.pack.card", { title: item.cardTitle })}</span> : null}
        {fromCandidate(item) ? <CandidateBadge /> : null}
        {(item.matched ?? []).length > 0 ? <span className="text-fg-muted">{t("ask.pack.matched", { list: (item.matched ?? []).join(", ") })}</span> : null}
      </button>
      {open ? <CodeQuote text={item.evidence.quote} className="bg-canvas-subtle" /> : null}
    </li>
  );
}

/** 근거 묶음: 답 쓰는 중이든 끝난 뒤든 늘 접힌 채로 시작한다. */
function PackList({ pack }: { pack: Pack }) {
  const t = useT();
  const items = pack.items ?? [];
  if (items.length === 0) {
    return <p className="text-sm text-fg-secondary">{t("ask.pack.empty")}</p>;
  }
  return (
    <Fold title={t("ask.pack.label")} count={items.length}>
      <ul className="flex flex-col">{items.map((it) => <PackRow key={it.ref} item={it} />)}</ul>
      {pack.hidden ? <p className="pt-1 text-xs text-fg-muted">{t("ask.pack.hidden", { count: pack.hidden })}</p> : null}
    </Fold>
  );
}

const PACK_ONLY_TEXT: Record<string, MessageKey> = {
  disabled: "ask.pack_only.disabled",
  consent: "ask.pack_only.consent",
  no_llm: "ask.pack_only.no_llm",
};

/** 이 답이 근거 묶음만인 까닭. AI 가 꺼져 온 답(aiOff)은 화면 머리 아래 배너 하나가 같은 말과 켜는 곳을 알리므로 여기서는 쓰지 않는다. */
function PackOnlyNote({ reason }: { reason?: string }) {
  const t = useT();
  return <p className="bg-canvas-subtle px-3 py-2 text-sm text-fg-secondary">{t(PACK_ONLY_TEXT[reason ?? ""] ?? PACK_ONLY_TEXT.no_llm!)}</p>;
}

/** AI 가 꺼져 근거 묶음만 온 답인가 — 화면이 배너를 띄울지 정한다. */
export function aiOff(answer: Answer | null | undefined): boolean {
  return answer?.mode === "pack_only" && (answer.reason === "disabled" || answer.reason === "consent");
}

/** 모름 행 오른쪽 동작([복사]) — 대화 화면이 정한다. */
export type UnknownAction = (unknown: Unknown, index: number) => ReactNode;

/** 옛 답(세부 없는 모름)인지 — 질문과 이유만 그린다. */
function hasDetail(u: Unknown): boolean {
  return Boolean(u.missing) || (u.evidenceIds ?? []).length > 0 || (u.lookNext ?? []).length > 0 || (u.askWho ?? []).length > 0;
}

/** 모름 한 항목(결정 27): 굵은 질문 아래 본 근거 · 빠진 것 · 다음에 볼 곳 · 물어볼 사람. 본 근거 칩은 답 문장의 근거 칩과 같이 그 자리에 원문을 편다. */
function UnknownItem({ u, pack, action }: { u: Unknown; pack?: Pack; action?: ReactNode }) {
  const t = useT();
  const [open, setOpen] = useState<string | null>(null);
  const itemOf = (ref: string) => pack?.items?.find((it) => it.ref === ref);
  const item = open ? itemOf(open) : undefined;
  if (!hasDetail(u)) {
    return (
      <li className="flex items-start gap-2 py-3 first:pt-0">
        <span className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="text-base text-fg"><InlineText text={u.question} /></span>
          {u.why ? <span className="text-xs text-fg-muted"><InlineText text={u.why} /></span> : null}
        </span>
        {action}
      </li>
    );
  }
  const seen = u.evidenceIds ?? [];
  const next = u.lookNext ?? [];
  const who = u.askWho ?? [];
  const missing = u.missing || u.why;
  const row = "grid grid-cols-1 gap-x-4 gap-y-1 sm:grid-cols-[8rem_minmax(0,1fr)]";
  return (
    <li className="flex flex-col gap-2 py-4 first:pt-0">
      <div className="flex items-start gap-2">
        <p className="min-w-0 flex-1 text-base font-semibold text-fg"><InlineText text={u.question} /></p>
        {action}
      </div>
      <dl className="flex flex-col gap-2 text-sm">
        {seen.length > 0 ? (
          <div className={row}>
            <dt className="text-fg-secondary">{t("ask.unknowns.seen")}</dt>
            <dd className="flex min-w-0 flex-wrap items-center gap-1">
              {seen.map((ref) => <EvidenceChip key={ref} refId={ref} item={itemOf(ref)} open={open === ref} onToggle={() => setOpen((v) => (v === ref ? null : ref))} />)}
            </dd>
          </div>
        ) : null}
        {missing ? (
          <div className={row}>
            <dt className="text-fg-secondary">{t("ask.unknowns.missing")}</dt>
            <dd className="min-w-0 break-words text-fg"><InlineText text={missing} /></dd>
          </div>
        ) : null}
        {next.length > 0 ? (
          <div className={row}>
            <dt className="text-fg-secondary">{t("ask.unknowns.look_next")}</dt>
            <dd className="flex min-w-0 flex-wrap gap-1">
              {next.map((n) => <code key={n} className="break-all bg-canvas-subtle px-1 font-mono text-xs text-fg">{n}</code>)}
            </dd>
          </div>
        ) : null}
        {who.length > 0 ? (
          <div className={row}>
            <dt className="text-fg-secondary">{t("ask.unknowns.ask_who")}</dt>
            <dd className="flex min-w-0 flex-wrap gap-x-3 gap-y-1">
              {who.map((p) => (
                <span key={p.name} className="flex items-baseline gap-1">
                  <span className="text-fg">{p.name}</span>
                  {p.window && p.commits ? <span className="text-xs text-fg-muted">{commitsIn(p.window, p.commits)}</span> : null}
                </span>
              ))}
            </dd>
          </div>
        ) : null}
      </dl>
      {item ? <EvidenceOpen item={{ evidence: item.evidence }} index={Number(item.ref.slice(1)) - 1} onClose={() => setOpen(null)} /> : null}
    </li>
  );
}

/** 근거로 확인 못 한 것(결정 27): 접지 않고 항목마다 자세히 편다. 사용자가 답할 칸이 아니라 담당자에게 물을 질문. */
function Unknowns({ list, pack, action }: { list: Unknown[]; pack?: Pack; action?: UnknownAction }) {
  const t = useT();
  if (list.length === 0) { return null; }
  const title = t("ask.unknowns.title");
  return (
    <section aria-label={title} className="flex flex-col gap-3 border-t border-line-subtle pb-3 pt-3">
      <h3 className="flex items-center gap-2 text-sm font-semibold text-warning">
        <span>{title}</span>
        <span className="font-normal text-fg-muted">{list.length}</span>
      </h3>
      <ul aria-label={t("ask.unknowns.label")} className="flex flex-col divide-y divide-line-subtle">
        {list.map((u, i) => <UnknownItem key={i} u={u} pack={pack} action={action ? action(u, i) : undefined} />)}
      </ul>
    </section>
  );
}

function Unseen({ list }: { list: string[] }) {
  const t = useT();
  if (list.length === 0) { return null; }
  return (
    <Fold title={t("ask.unseen.title")} count={list.length}>
      <ul className="flex list-disc flex-col gap-1 pl-4 text-sm text-fg-secondary">
        {list.map((u, i) => <li key={i}><InlineText text={u} /></li>)}
      </ul>
    </Fold>
  );
}

function Removed({ answer }: { answer: Answer }) {
  const t = useT();
  const n = answer.removedEvidence + answer.removedClaims;
  if (n === 0) { return null; }
  return (
    <Fold title={t("ask.removed.title")} count={n}>
      <p className="text-xs text-fg-secondary">{t("ask.removed", { count: n, evidence: answer.removedEvidence, claims: answer.removedClaims })}</p>
      <ul className="flex flex-col gap-1 pt-1 text-xs text-fg-secondary">
        {(answer.removed ?? []).filter((r) => r.ref).map((r, i) => <li key={i}>{r.ref}: {r.reason} — “<InlineText text={r.claim} />”</li>)}
      </ul>
    </Fold>
  );
}

function PredictionCompare({ diff }: { diff: PredictionDiff }) {
  const t = useT();
  const wrong = diff.wrong ?? [];
  return (
    <p className="text-sm text-fg-secondary">
      {t("ask.compare", { matched: (diff.matched ?? []).length, missed: (diff.missed ?? []).length, wrong: wrong.length })}
      {wrong.length > 0 ? <span className="text-xs text-fg-muted">{t("ask.compare.not_in_evidence", { list: wrong.join(", ") })}</span> : null}
    </p>
  );
}

/** 답이 다루는 업무 기능(흐름 시작 API·흐름 안 API 가 속한 기능): 기능 페이지(같은 칸) + 고치면 챙길 사람·최근 변경. */
function AnswerContext({ pack }: { pack?: Pack }) {
  const t = useT();
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const features = useFeatures(pack?.flow ? ws : null).data?.features ?? [];
  const flow = pack?.flow;
  if (!flow || features.length === 0) { return null; }
  const keys = [flow.start, ...flow.steps.filter((s) => s.kind === "route" || s.kind === "handler").map((s) => s.id)];
  const f = keys.map((k) => featureOfRoute(features, k)).find(Boolean);
  if (!f) { return null; }
  const people = (f.people ?? []).slice(0, 4);
  return (
    <section aria-label={t("ask.context")} className="flex flex-col gap-2">
      <AppLink to={`/features/${encodeURIComponent(f.id)}`} className={cn("self-start text-sm font-semibold text-accent-text underline-offset-2 hover:underline", focusRing)}>
        {t("features.ask.to_feature", { name: f.name })}
      </AppLink>
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.change.people")}</h3>
        {people.length === 0 ? <span className="text-sm text-fg-muted">{t("features.page.change.no_people")}</span> : people.map((p) => (
          <span key={p.name} className="flex items-baseline gap-2 border border-line bg-canvas px-2 py-1">
            <span className="text-sm text-fg">{p.name}</span>
            <span className="text-xs text-fg-muted">{p.commits > 0 ? commitsIn(f.window, p.commits) : t("features.page.change.why_owner")}</span>
          </span>
        ))}
        {/* 고친 사람이 있으면 그 칸이 이미 기간·커밋 수를 말한다(기능 페이지와 같은 규칙) */}
        {people.some((p) => p.commits > 0) ? null : <span className="text-xs text-fg-secondary">{commitsIn(f.window, f.changes)}</span>}
      </div>
    </section>
  );
}

/** 답을 카드로 남겼으면 — 그 카드가 든 기능 페이지의 주의할 규칙으로(든 기능이 없으면 남겼다는 말만). */
function SavedCard({ id }: { id: string }) {
  const t = useT();
  const href = useFeatureLinks().card(id);
  return (
    <p className="text-xs text-success">
      {t("ask.turn.saved")}
      {href ? <AppLink to={href} className="underline-offset-2 hover:underline">{t("ask.turn.see_card")}</AppLink> : null}
    </p>
  );
}

/**
 * 질문 하나와 그 답(결정 17 — 접지 않은 첫 높이는 업무 말):
 * 진행 상태 → ① 업무 말 답(없으면 다시 묻기 안내) → ② 관련 기능(같은 칸) · 챙길 사람 · 최근 변경
 * → ③ 동작 흐름도·코드로 보면(접힘) → 근거로 확인 못 한 것(펼침, 결정 27) → 못 본 것·검증에서 빠진 것·근거 묶음(접힘).
 * 기능 페이지는 흐름도를 펼친 채 둔다(결정 13) — 접는 것은 답에서만.
 */
export function TurnView({ turn, unknownAction, titled = false, onRetry }: { turn: TurnData; unknownAction?: UnknownAction; titled?: boolean; onRetry?: () => void }) {
  const t = useT();
  const a = turn.answer;
  const claims = a?.claims ?? turn.claims;
  const done = turn.phase === "done" && !turn.error && a?.mode !== "pack_only";
  return (
    <article aria-label={t("ask.turn.label", { question: turn.question })} className="flex min-w-0 flex-col gap-4 border border-line bg-canvas-elevated p-4 md:p-6">
      <header className="flex flex-col gap-1">
        {/* 페이지 제목이 이미 이 질문이면(대화의 첫 질문) 카드 제목으로 다시 쓰지 않는다 */}
        {titled ? null : <h2 className="text-base font-semibold text-fg">{turn.question}</h2>}
        {turn.prediction ? <p className="text-sm text-fg-secondary">{t("ask.turn.prediction", { prediction: turn.prediction })}</p> : null}
        {claims.length > 0 ? <GradeLegend claims={claims} /> : null}
      </header>
      <Progress phase={turn.phase} />
      {turn.error && onRetry ? <ErrorState onRetry={onRetry} description={turn.error} /> : null}
      {turn.error && !onRetry ? <p role="alert" className="text-sm text-danger">{turn.error}</p> : null}
      {a && a.mode === "pack_only" && !aiOff(a) ? <PackOnlyNote reason={a.reason} /> : null}
      {hasLead(claims) ? <AnswerLead claims={claims} pack={turn.pack} /> : done && claims.length > 0 ? <ReaskNote question={turn.question} /> : null}
      {claims.length > 0 ? <AnswerImpact claims={claims} pack={turn.pack} /> : null}
      <AnswerContext pack={turn.pack} />
      {a?.prediction ? <PredictionCompare diff={a.prediction} /> : null}
      {turn.cardId ? <SavedCard id={turn.cardId} /> : null}
      <div className="flex flex-col">
        {claims.length > 0 && hasFlow(turn.pack) ? (
          <Fold title={t("ask.section.callflow")}>
            <AnswerFlow claims={claims} pack={turn.pack} hideTitle />
          </Fold>
        ) : null}
        {claims.length > 0 ? <AnswerCode claims={claims} pack={turn.pack} /> : null}
        {a ? <Unknowns list={a.unknowns ?? []} pack={turn.pack} action={unknownAction} /> : null}
        {a ? <Unseen list={a.unseen ?? []} /> : null}
        {a ? <Removed answer={a} /> : null}
        {turn.pack ? <PackList pack={turn.pack} /> : null}
      </div>
    </article>
  );
}
