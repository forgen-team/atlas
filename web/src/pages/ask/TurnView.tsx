import { useEffect, useRef, useState, type ReactNode } from "react";
import { ErrorState, Sheet } from "@forgen-team/ui";
import { chipLabel, EvidenceView, locationLabel } from "@/src/pages/knowledge/EvidenceView";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useWidth } from "@/src/shared/lib/useWidth";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { evidenceKindLabel, GRADE_ORDER, GRADES } from "@/src/shared/lib/knowledge-labels";
import { CodeQuote } from "@/src/shared/ui/CodeQuote";
import { CoverageChip, CoverageDetail, type Coverage } from "@/src/shared/ui/CoverageBar";
import { FoldTabs, type FoldTab } from "@/src/shared/ui/Fold";
import { CandidateBadge, ConflictMark, GradeBadge, isConfirmed } from "@/src/shared/ui/KnowledgeBadges";
import { featureOfRoute, useFeatures } from "@/src/pages/features/api";
import { useFeatureLinks } from "@/src/pages/features/links";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { commitsIn } from "@/src/shared/lib/people";
import { AnswerFlow, hasFlow } from "./AnswerFlow";
import { AnswerOrder, heroBlocks, HeroView, railSteps, type RenderClaims } from "./AnswerHero";
import { REPORT_SUBHEAD_TEXT, ReportCard } from "@/src/shared/ui/ReportCard";
import { AnswerSummary, answerUses, otherScreens, usedCodeNames, UsesTable } from "./AnswerUses";
import { AnswerPath, pathHasConds, pathSteps, usesBesidePath } from "./AnswerPath";
import type { Answer, AnswerClaim, ClaimRole, Pack, PackItem, PredictionDiff, Unknown } from "./api";
import type { Phase } from "./useAskStream";

export interface TurnData {
  question: string;
  prediction?: string;
  pack?: Pack;
  coverage?: Coverage;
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
  { id: "reading", label: "ask.phase.reading" },
];

const SOURCE_LABELS: Record<PackItem["source"], MessageKey> = { card: "ask.source.card", symbol: "ask.source.symbol", code: "ask.source.code", item: "ask.source.item", flow: "ask.source.flow", impact: "ask.source.impact" };

/** 사람이 확인하지 않은 카드에서 온 근거인지 */
function fromCandidate(item: PackItem | undefined): boolean {
  return Boolean(item?.cardId) && !isConfirmed(item?.cardStatus);
}

/** 진행 상태: 근거 찾는 중 → 답 쓰는 중 → 검증 중 → 코드 더 읽는 중(처음 답이 이미 보이는 동안. 지금 단계만 강조). */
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
          return <code key={i} className="break-words bg-canvas-subtle px-1 font-mono text-sm text-fg">{part.slice(1, -1)}</code>;
        }
        if (part.length > 4 && part.startsWith("**") && part.endsWith("**")) {
          return <strong key={i} className="font-semibold">{part.slice(2, -2)}</strong>;
        }
        return part;
      })}
    </>
  );
}

/**
 * 근거 서랍: 근거 칩을 누르면 오른쪽(폰은 아래)에 그 코드 원문과 대조 결과, 이 근거를 쓴 답 문장 번호.
 * 답 문장 사이에 원문을 펴면 아래 표·블록이 밀려나므로 서랍으로 띄운다.
 */
function EvidenceDrawer({ item, verify, usedBy, onClose }: { item: PackItem; verify?: NonNullable<AnswerClaim["evidence"]>[number]["verify"]; usedBy?: number[]; onClose: () => void }) {
  const t = useT();
  return (
    <Sheet open desktop="side" onOpenChange={(open) => { if (!open) { onClose(); } }} title={`${item.ref} · ${chipLabel(item.evidence)}`}
      description={usedBy && usedBy.length > 0 ? t("ask.evidence.used_by", { count: usedBy.length, list: usedBy.map((n) => `#${n}`).join(", ") }) : undefined}>
      <ul><EvidenceView item={{ evidence: item.evidence, verify }} index={Number(item.ref.slice(1)) - 1} /></ul>
    </Sheet>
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
      className={cn("inline-flex h-6 max-w-full items-center border px-2 align-middle font-mono text-xs", focusRing,
        fromCandidate(item) ? "border-dashed" : "",
        open ? "border-accent bg-accent-subtle text-accent-text" : "border-line text-fg-secondary hover:bg-canvas-hover")}>
      <span className="truncate">{label}</span>
    </button>
  );
}

/** 주장 하나: 등급 기호 + 문장(인라인 코드) + 근거 칩(누르면 원문이 그 자리에 펼쳐진다). */
function ClaimLine({ claim, number, pack, lead, quiet, all }: { claim: AnswerClaim; number: number; pack?: Pack; lead?: boolean; quiet?: boolean; all?: AnswerClaim[] }) {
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
        <p className={cn("min-w-0 flex-1 text-fg", quiet ? "text-sm" : "text-base", lead && !quiet ? "font-medium" : "")}>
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
      {item ? <EvidenceDrawer item={item} verify={verify} usedBy={usedBy(all, item.ref)} onClose={() => setOpen(null)} /> : null}
    </li>
  );
}

/** 이 근거를 쓴 답 문장 번호들(서랍 머리). */
function usedBy(claims: AnswerClaim[] | undefined, ref: string): number[] {
  return (claims ?? []).map((c, i) => ((c.evidence ?? []).some((e) => e.ref === ref) ? i + 1 : 0)).filter(Boolean);
}

/** 근거 칩만(문장 없이): 주인공 행을 펼쳤을 때 위 짧은 답에 이미 보이는 문장은 다시 쓰지 않고 그 문장의 근거만 — 누르면 같은 서랍. */
function EvidenceChips({ refs, pack, all, label }: { refs: string[]; pack?: Pack; all: AnswerClaim[]; label: string }) {
  const [open, setOpen] = useState<string | null>(null);
  const itemOf = (ref: string) => pack?.items?.find((it) => it.ref === ref);
  const item = open ? itemOf(open) : undefined;
  const verify = open ? all.flatMap((c) => c.evidence ?? []).find((e) => e.ref === open)?.verify : undefined;
  return (
    <div role="group" aria-label={label} className="flex flex-wrap items-center gap-1">
      {refs.map((r) => <EvidenceChip key={r} refId={r} item={itemOf(r)} open={open === r} onToggle={() => setOpen((v) => (v === r ? null : r))} />)}
      {item ? <EvidenceDrawer item={item} verify={verify} usedBy={usedBy(all, item.ref)} onClose={() => setOpen(null)} /> : null}
    </div>
  );
}

/** 등급 기호 풀이 — 이 답에 나온 등급만. */
function GradeLegend({ claims }: { claims: AnswerClaim[] }) {
  const t = useT();
  const shown = GRADE_ORDER.filter((g) => claims.some((c) => c.grade === g));
  if (shown.length === 0) { return null; }
  return (
    <ul aria-label={t("ask.legend")} className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-fg-secondary">
      {shown.map((g) => <li key={g} className="inline-flex items-center gap-1 whitespace-nowrap"><span aria-hidden="true">{GRADES[g].mark}</span>{GRADES[g].label}</li>)}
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

const headingClass = REPORT_SUBHEAD_TEXT;

function ClaimList({ items, pack, lead, quiet, label, all }: { items: Numbered[]; pack?: Pack; lead?: boolean; quiet?: boolean; label: string; all?: AnswerClaim[] }) {
  return (
    <ol aria-label={label} className={cn("flex flex-col", quiet ? "gap-1" : "gap-2")}>
      {items.map((n) => <ClaimLine key={n.number} claim={n.claim} number={n.number} pack={pack} lead={lead} quiet={quiet} all={all} />)}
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

/** ① 설명 칸(업무 말 답, role answer): 결론·동작 순서 아래, 쓰는 곳 위(결론이나 쓰는 곳이 있으면 한 단계 작은 글자로 — 요약이 머리). 없으면 ReaskNote 가 그 자리에 온다. */
function AnswerLead({ claims, pack, quiet }: { claims: AnswerClaim[]; pack?: Pack; quiet?: boolean }) {
  const t = useT();
  const groups = groupClaims(claims);
  if (!groups || groups.lead.length === 0) { return null; }
  return (
    <ReportCard title={t("ask.section.answer")}>
      <ClaimList items={groups.lead} pack={pack} lead quiet={quiet} label={t("ask.section.answer")} all={claims} />
    </ReportCard>
  );
}

/** ①-2 영향 범위 질문의 곳: 함께 바꿀 곳 · 확인할 곳 · 영향 없는 곳 — 답 바로 아래 펼침. */
function AnswerImpact({ claims, pack }: { claims: AnswerClaim[]; pack?: Pack }) {
  const t = useT();
  const sections = (groupClaims(claims)?.sections ?? []).filter((s) => IMPACT_SECTIONS.has(s.id));
  if (sections.length === 0) { return null; }
  return (
    <>
      {sections.map((s) => {
        const title = t(SECTIONS.find((x) => x.id === s.id)!.title);
        return (
          <ReportCard key={s.id} title={title} className={s.id === "check" ? "border-l-2 border-l-warning" : undefined}>
            <ClaimList items={s.items} pack={pack} label={title} all={claims} />
          </ReportCard>
        );
      })}
    </>
  );
}

/** 자세한 규칙(탭): 업무 말 답 뒤의 구역별 주장(코드 이름·근거 칩). 역할이 없는 옛 답은 통째로. 영향 범위 구역은 AnswerImpact 가 그린다. */
function codeClaims(claims: AnswerClaim[]): { count: number; sections: Array<{ id: SectionId | "all"; items: Numbered[] }> } {
  const all = groupClaims(claims);
  if (!all) { return { count: claims.length, sections: [{ id: "all", items: claims.map((claim, i) => ({ claim, number: i + 1 })) }] }; }
  const sections = all.sections.filter((s) => !IMPACT_SECTIONS.has(s.id));
  return { count: sections.reduce((n, s) => n + s.items.length, 0), sections };
}

function AnswerCode({ claims, pack }: { claims: AnswerClaim[]; pack?: Pack }) {
  const t = useT();
  const { sections } = codeClaims(claims);
  return (
    <div className="flex flex-col gap-4">
      {sections.map((s) => {
        const title = s.id === "all" ? t("ask.turn.answer") : t(SECTIONS.find((x) => x.id === s.id)!.title);
        return (
          <section key={s.id} aria-label={title} className="flex flex-col gap-2">
            {s.id === "all" ? null : <h3 className={cn(headingClass, s.id === "conflict" ? "text-danger" : "")}>{title}</h3>}
            <ClaimList items={s.items} pack={pack} label={title} all={claims} />
          </section>
        );
      })}
    </div>
  );
}

/** 근거 항목의 종류 표시: 서버가 코드 색인을 검색한 결과는 「코드 검색 결과」 하나로, 나머지는 「종류 · 출처」. */
export function packItemKind(item: PackItem, t: (key: MessageKey) => string): string {
  if (item.evidence.derivedFrom === "search") { return t("ask.source.search"); }
  return `${evidenceKindLabel(item.evidence.kind)} · ${t(SOURCE_LABELS[item.source])}`;
}

/** 근거 묶음의 한 항목(답 없이 보여 줄 때·묶음 전체 보기): 위치 · 출처 · 맞은 말, 누르면 원문. */
function PackRow({ item }: { item: PackItem }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <li className="flex flex-col gap-2 border-t border-line-subtle py-2 first:border-t-0">
      <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)} className={cn("flex min-h-touch flex-wrap items-center gap-x-2 gap-y-1 text-left text-xs", focusRing)}>
        <span className="font-medium text-fg">{item.ref}</span>
        <span className="text-fg-secondary">{packItemKind(item, t)}</span>
        <code className="min-w-0 break-keep [overflow-wrap:anywhere] text-fg">{item.label}</code>
        {item.cardTitle ? <span className="text-fg-secondary">{t("ask.pack.card", { title: item.cardTitle })}</span> : null}
        {fromCandidate(item) ? <CandidateBadge /> : null}
        {(item.matched ?? []).length > 0 ? <span className="text-fg-muted">{t("ask.pack.matched", { list: (item.matched ?? []).join(", ") })}</span> : null}
      </button>
      {open ? <CodeQuote text={item.evidence.quote} className="bg-canvas-subtle" /> : null}
    </li>
  );
}

/** 근거 코드(탭): 이 답이 받은 근거 묶음 전체. */
function PackList({ pack }: { pack: Pack }) {
  const t = useT();
  return (
    <>
      <ul className="flex flex-col">{(pack.items ?? []).map((it) => <PackRow key={it.ref} item={it} />)}</ul>
      {pack.hidden ? <p className="pt-1 text-xs text-fg-muted">{t("ask.pack.hidden", { count: pack.hidden })}</p> : null}
    </>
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

/** 모름 항목에서 이름 칸(8rem)을 값 옆에 둘 최소 폭 */
const UNKNOWN_SIDE_MIN = 400;

/** 모름 한 항목(결정 27): 굵은 질문 아래 본 근거 · 빠진 것 · 다음에 볼 곳 · 물어볼 사람. 본 근거 칩은 답 문장의 근거 칩과 같이 그 자리에 원문을 편다. */
function UnknownItem({ u, pack, action }: { u: Unknown; pack?: Pack; action?: ReactNode }) {
  const t = useT();
  const [open, setOpen] = useState<string | null>(null);
  // 이름 칸(8rem)을 옆에 둘지는 이 항목의 실제 폭으로(창 폭이 아니라 — Witems 셸 안은 본문이 좁다)
  const [measure, width] = useWidth();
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
  const row = cn("grid gap-x-4 gap-y-1", width >= UNKNOWN_SIDE_MIN ? "grid-cols-[8rem_minmax(0,1fr)]" : "grid-cols-1");
  return (
    <li ref={measure} className="flex flex-col gap-2 py-4 first:pt-0">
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
              {next.map((n) => <code key={n} className="break-keep [overflow-wrap:anywhere] bg-canvas-subtle px-1 font-mono text-xs text-fg">{n}</code>)}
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
      {item ? <EvidenceDrawer item={item} onClose={() => setOpen(null)} /> : null}
    </li>
  );
}

/** 담당자에게 물어볼 것(탭, 결정 27): 항목마다 본 근거 · 빠진 것 · 다음에 볼 곳 · 물어볼 사람. 사용자가 답할 칸이 아니라 담당자에게 물을 질문. */
function Unknowns({ list, pack, action }: { list: Unknown[]; pack?: Pack; action?: UnknownAction }) {
  const t = useT();
  return (
    <ul aria-label={t("ask.unknowns.label")} className="flex flex-col divide-y divide-line-subtle">
      {list.map((u, i) => <UnknownItem key={i} u={u} pack={pack} action={action ? action(u, i) : undefined} />)}
    </ul>
  );
}

function Unseen({ list }: { list: string[] }) {
  return (
    <ul className="flex list-disc flex-col gap-1 pl-4 text-sm text-fg-secondary">
      {list.map((u, i) => <li key={i}><InlineText text={u} /></li>)}
    </ul>
  );
}

function Removed({ answer }: { answer: Answer }) {
  const t = useT();
  const n = answer.removedEvidence + answer.removedClaims;
  return (
    <>
      <p className="text-xs text-fg-secondary">{t("ask.removed", { count: n, evidence: answer.removedEvidence, claims: answer.removedClaims })}</p>
      <ul className="flex flex-col gap-1 pt-1 text-xs text-fg-secondary">
        {(answer.removed ?? []).filter((r) => r.ref).map((r, i) => <li key={i}>{r.ref}: {r.reason} — “<InlineText text={r.claim} />”</li>)}
      </ul>
    </>
  );
}

/** 답 아래 탭 줄: 자세한 규칙 · 담당자에게 물어볼 것 · 읽지 않은 코드 · 근거 코드 n곳 · 뺀 문장 — 있는 것만. */
function useExtraTabs(turn: TurnData, claims: AnswerClaim[], unknownAction?: UnknownAction): FoldTab[] {
  const t = useT();
  const a = turn.answer;
  const tabs: FoldTab[] = [];
  const code = claims.length > 0 ? codeClaims(claims) : null;
  if (code && code.count > 0) { tabs.push({ id: "code", title: t("ask.section.code"), count: code.count, content: <AnswerCode claims={claims} pack={turn.pack} /> }); }
  const unknowns = a?.unknowns ?? [];
  if (unknowns.length > 0) { tabs.push({ id: "ask", title: t("ask.unknowns.title"), count: unknowns.length, tone: "warning", content: <Unknowns list={unknowns} pack={turn.pack} action={unknownAction} /> }); }
  const unseen = a?.unseen ?? [];
  if (unseen.length > 0) { tabs.push({ id: "unseen", title: t("ask.unseen.title"), count: unseen.length, content: <Unseen list={unseen} /> }); }
  const items = turn.pack?.items ?? [];
  if (turn.pack && items.length > 0) { tabs.push({ id: "pack", title: t("ask.pack.label"), count: t("ask.pack.places", { count: items.length }), content: <PackList pack={turn.pack} /> }); }
  const removed = a ? a.removedEvidence + a.removedClaims : 0;
  if (a && removed > 0) { tabs.push({ id: "removed", title: t("ask.removed.title"), count: removed, content: <Removed answer={a} /> }); }
  return tabs;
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
    <ReportCard title={t("ask.context")}>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
        <AppLink to={`/features/${encodeURIComponent(f.id)}`} className={cn("text-sm font-semibold text-accent-text underline-offset-2 hover:underline", focusRing)}>
          {t("features.ask.to_feature", { name: f.name })}
        </AppLink>
        <div className="flex flex-wrap items-center gap-2">
          <h4 className={REPORT_SUBHEAD_TEXT}>{t("features.page.change.people")}</h4>
          {people.length === 0 ? <span className="text-sm text-fg-muted">{t("features.page.change.no_people")}</span> : people.map((p) => (
            <span key={p.name} className="flex items-baseline gap-2 border border-line bg-canvas px-2 py-1">
              <span className="text-sm text-fg">{p.name}</span>
              <span className="text-xs text-fg-muted">{p.commits > 0 ? commitsIn(f.window, p.commits) : t("features.page.change.why_owner")}</span>
            </span>
          ))}
          {/* 고친 사람이 있으면 그 칸이 이미 기간·커밋 수를 말한다(기능 페이지와 같은 규칙) */}
          {people.some((p) => p.commits > 0) ? null : <span className="text-xs text-fg-secondary">{commitsIn(f.window, f.changes)}</span>}
        </div>
      </div>
    </ReportCard>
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
 * 질문 하나와 그 답(리포트처럼 덩어리마다 따로 칸 — 바깥 큰 테두리 없음, 결론은 맨 위 요약 띠):
 * 머리줄(질문 · 오른쪽에 등급 풀이와 본 코드 칩) → 진행 상태 →
 * 결론 한 문장 → 동작 경로(정적 분석 — 단계마다 갈라지는 조건·저장, 없는 옛 답은 동작 순서: AI 동작 단계, 없으면 호출 사슬에서 답에 나온 단계 — 칸 머리 오른쪽에 「도표로 보기」) →
 * 설명(업무 말 답 문장, 근거 표시 그대로) → 「쓰는 곳」 표(화면 · 요청 코드 · API · 서버 · 저장 표 · 읽기만 표를 층별로 전부) →
 * 입력 값 · 막히는 조건 · 사람 블록(AI 가 고른 것 모두, 주인공 먼저) → 영향 범위 곳 → 아래 탭 줄(자세한 규칙 · 물어볼 것 · 읽지 않은 코드 · 근거 코드 · 뺀 문장) → 관련 기능.
 * 옆 레일은 없다. 호출 사슬이 없는 옛 답은 쓰는 곳 표·동작 순서 없이 나머지 그대로(동작 단계 블록이 있으면 블록 자리에).
 */
export function TurnView({ turn, unknownAction, titled = false, onRetry, retryDisabled = false }: { turn: TurnData; unknownAction?: UnknownAction; titled?: boolean; onRetry?: () => void; retryDisabled?: boolean }) {
  const t = useT();
  const a = turn.answer;
  const claims = a?.claims ?? turn.claims;
  const done = turn.phase === "done" && !turn.error && a?.mode !== "pack_only";
  const [coverageOpen, setCoverageOpen] = useState(false);
  const [chart, setChart] = useState(false);
  const blocks = heroBlocks(a?.hero, a?.faces);
  const tabs = useExtraTabs(turn, claims, unknownAction);
  const flow = claims.length > 0 && hasFlow(turn.pack) ? turn.pack?.flow : null;
  const lead = hasLead(claims);
  // 동작 경로(정적 분석 — AI 가 꺼진 답에도 있다): 있으면 동작 순서 자리를 맡고, AI 동작 단계·막히는 경우 블록과 쓰는 곳 표에서 겹치는 것을 걷어낸다
  const path = pathSteps(turn.pack?.flow);
  const uses = usesBesidePath(flow ? answerUses(flow, claims, a?.names) : [], path);
  const conclusion = a?.conclusion?.text?.trim() ? a.conclusion : null;
  // 동작 순서: 사슬이 있을 때만 — AI 동작 단계 블록이 있으면 그것, 없으면 사슬에서 답에 나온 단계. 사슬이 없으면 동작 단계 블록은 다른 블록과 같은 자리
  const stepsBlock = blocks.find((b) => b.kind === "steps");
  const order = flow ? (stepsBlock?.items ?? railSteps(flow, claims, a?.names)) : [];
  const shownBlocks = blocks.filter((b) => !((flow || path.length > 0) && b.kind === "steps") && !(b.kind === "checks" && pathHasConds(path)));
  // 주 블록: 답 데이터의 hero 가 보이는 블록이면(동작 단계 hero 는 이미 결론 바로 아래 동작 순서) — 없으면 순서 그대로
  const mainBlock = a?.hero ? shownBlocks.find((b) => b.kind === a.hero!.kind) : undefined;
  // 쓰는 곳 이름을 누르면 그 코드의 근거 서랍
  const [openUse, setUseRef] = useState<string | null>(null);
  const useItem = openUse ? turn.pack?.items?.find((it) => it.ref === openUse) : undefined;
  // 행을 펼친 자리: 위 짧은 답에 이미 보이는 문장은 근거 칩만, 그 밖의 문장(행 글자에 없는 덧붙임)은 문장째로
  const renderClaims: RenderClaims = (numbers, label, read = []) => {
    const real = numbers.filter((n) => claims[n - 1]);
    const shown = lead ? real.filter((n) => claims[n - 1]!.role === "answer") : [];
    const extra = real.filter((n) => !shown.includes(n));
    // read: 답 문장 없이 코드에서 읽은 줄(목록 값의 요소 칸)의 근거 — 칩만
    const refs = [...new Set([...read, ...shown.flatMap((n) => (claims[n - 1]!.evidence ?? []).map((e) => e.ref))])];
    return (
      <div className="flex min-w-0 flex-col gap-2">
        {refs.length > 0 ? <EvidenceChips refs={refs} pack={turn.pack} all={claims} label={label} /> : null}
        {extra.length > 0 ? <ClaimList items={extra.map((n) => ({ claim: claims[n - 1]!, number: n }))} pack={turn.pack} label={label} all={claims} /> : null}
        {real.length === 0 && read.length === 0 ? <p className="text-xs text-fg-muted">{t("ask.rail.no_claims")}</p> : null}
      </div>
    );
  };
  const chartRef = useRef<HTMLDivElement>(null);
  // 「도표로 보기」를 누르면 아래에 열린 도표로 데려간다
  useEffect(() => { if (chart) { chartRef.current?.scrollIntoView?.({ block: "start", behavior: "smooth" }); } }, [chart]);
  const showHead = !titled || claims.length > 0 || Boolean(turn.coverage?.repos?.length);
  const leadView = lead ? <AnswerLead claims={claims} pack={turn.pack} quiet={Boolean(conclusion) || uses.length > 0} /> : done && claims.length > 0 ? <ReaskNote question={turn.question} /> : null;
  return (
    // 바깥 큰 테두리 없이 덩어리마다 따로 칸(ReportCard)을 쌓는다 — 리포트처럼 경계가 보이게
    <article aria-label={t("ask.turn.label", { question: turn.question })} className="flex min-w-0 flex-col gap-3">
      {showHead ? (
        <header className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          {/* 페이지 제목이 이미 이 질문이면(대화의 첫 질문) 카드 제목으로 다시 쓰지 않는다 */}
          {titled ? null : <h2 className="min-w-0 text-base font-semibold text-fg">{turn.question}</h2>}
          {/* 줄지 않는다: 질문이 길면 범례는 다음 줄로 내려간다(좁은 폭에서 범례가 한 글자씩 세로로 찌그러지지 않게) */}
          <span className="flex flex-1 flex-wrap items-center justify-end gap-x-3 gap-y-1">
            {claims.length > 0 ? <GradeLegend claims={claims} /> : null}
            <CoverageChip coverage={turn.coverage} open={coverageOpen} onToggle={() => setCoverageOpen((v) => !v)} />
          </span>
        </header>
      ) : null}
      {coverageOpen && turn.coverage ? <div className="border border-line-subtle bg-canvas-subtle p-3"><CoverageDetail coverage={turn.coverage} /></div> : null}
      {turn.prediction ? <p className="text-sm text-fg-secondary">{t("ask.turn.prediction", { prediction: turn.prediction })}</p> : null}
      <Progress phase={turn.phase} />
      {turn.error && onRetry ? <ErrorState onRetry={onRetry} disabled={retryDisabled} title={t("ask.error")} description={turn.error === t("ask.error") ? undefined : turn.error} /> : null}
      {turn.error && !onRetry ? <p role="alert" className="text-sm text-danger">{turn.error}</p> : null}
      {a && a.mode === "pack_only" && !aiOff(a) ? <PackOnlyNote reason={a.reason} /> : null}
      {a && a.mode === "pack_only" && (turn.pack?.items ?? []).length === 0 ? <p className="text-sm text-fg-secondary">{t("ask.pack.empty")}</p> : null}
      <AnswerSummary conclusion={conclusion} />
      {/* 질문이 겨냥한 주 블록(답 데이터 hero — AI 가 「이 질문에 한눈에 답하는 블록」으로 고른 것, internal/ask/hero.go)은 결론 바로 아래(감사 N-03). 질문 낱말로 가르지 않는다 */}
      {mainBlock ? <HeroView hero={mainBlock} renderClaims={renderClaims} /> : null}
      {/* 「어떻게 동작하나」가 첫 화면에 — 그다음 동작 순서, 설명(업무 말 답), 쓰는 곳 */}
      {path.length > 0 ? (
        <AnswerPath path={path} total={turn.pack?.flow?.pathTotal} omitted={turn.pack?.flow?.pathOmitted} claims={claims} names={a?.names} renderClaims={claims.length > 0 ? renderClaims : undefined} onOpen={setUseRef} chartOpen={chart} onChart={flow ? () => setChart((v) => !v) : undefined}>
          {chart && flow ? <div ref={chartRef} className="min-w-0 scroll-mt-16 border-t border-line-subtle pt-3"><AnswerFlow claims={claims} pack={turn.pack} names={a?.names} hideTitle /></div> : null}
        </AnswerPath>
      ) : (
        <AnswerOrder items={order} known={usedCodeNames(uses)} alts={flow ? otherScreens(flow, a?.names) : []} chartOpen={chart} onChart={flow ? () => setChart((v) => !v) : undefined} renderClaims={renderClaims}>
          {chart && flow ? <div ref={chartRef} className="min-w-0 scroll-mt-16 border-t border-line-subtle pt-3">{/* 접기는 칸 머리 버튼 하나만 — 도표 안 접기 버튼은 그리지 않는다(onClose 를 넘기지 않음) */}<AnswerFlow claims={claims} pack={turn.pack} names={a?.names} hideTitle /></div> : null}
        </AnswerOrder>
      )}
      {leadView}
      <UsesTable groups={uses} onOpen={setUseRef} />
      {/* 쓰는 곳 이름은 답 문장이 아니다 — 다른 문장의 대조 결과를 끌어오지 않고 코드만 */}
      {useItem ? <EvidenceDrawer item={useItem} usedBy={usedBy(claims, useItem.ref)} onClose={() => setUseRef(null)} /> : null}
      {shownBlocks.filter((b) => b !== mainBlock).map((b) => <HeroView key={b.kind} hero={b} renderClaims={renderClaims} />)}
      {claims.length > 0 ? <AnswerImpact claims={claims} pack={turn.pack} /> : null}
      {a?.prediction ? <PredictionCompare diff={a.prediction} /> : null}
      {turn.cardId ? <SavedCard id={turn.cardId} /> : null}
      <FoldTabs tabs={tabs} label={t("ask.answer.extras")} />
      <AnswerContext pack={turn.pack} />
    </article>
  );
}
