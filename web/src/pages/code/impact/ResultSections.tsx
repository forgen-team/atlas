import type { ReactNode } from "react";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { windowLabel } from "@/src/shared/lib/people";
import { useFeatureLinks } from "@/src/pages/features/links";
import { CandidateSplit } from "./CandidateSplit";
import { CandidateBadge, GradeBadge, isConfirmed } from "@/src/shared/ui/KnowledgeBadges";
import type { ImpactGraph, ImpactNode, ImpactSummary } from "./api";
import { rankReasonText, summaryStatusText, unseenKindText } from "./labels";
import { CertaintyBadge, NodeList } from "./NodeList";

export function Section({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <h2 className="text-base font-medium text-fg">{title}{count !== undefined ? <span className="ml-1.5 text-sm font-normal text-fg-muted tabular-nums">{count}</span> : null}</h2>
      {children}
    </section>
  );
}

/** L7 요약: 인용 검증을 통과한 문장만, 문장마다 등급과 근거 칩(노드 이름). */
export function SummarySection({ summary, byId }: { summary: ImpactSummary | undefined; byId: Map<string, ImpactNode> }) {
  const t = useT();
  if (!summary) { return null; }
  if (summary.status !== "ok") {
    return <p className="rounded-lg bg-canvas-subtle px-3 py-2 text-sm text-fg-secondary">{summaryStatusText(summary.status) ?? summary.message}</p>;
  }
  return (
    <Section title={t("code.summary.title")}>
      <ul className="flex flex-col gap-2">
        {summary.items.map((it, i) => (
          <li key={i} className="flex flex-col gap-1 rounded-lg border border-line px-3 py-2">
            <span className="flex items-start gap-2"><GradeBadge grade={it.grade} compact /><span className="text-sm text-fg">{it.text}</span></span>
            <span className="flex flex-wrap gap-1">
              {it.nodes.map((id) => {
                const n = byId.get(id);
                return <span key={id} className="rounded bg-canvas-subtle px-1.5 py-0.5 text-xs text-fg-secondary break-all">{n ? `${n.source} · ${n.symbol ?? n.path}` : id}</span>;
              })}
            </span>
          </li>
        ))}
      </ul>
      {summary.removed.length > 0 ? <p className="text-xs text-fg-muted">{t("code.summary.removed", { count: summary.removed.length })}</p> : null}
    </Section>
  );
}

/** 위에서 20개 — 연결·이력·폴더 가까움을 합친 점수순. 사람은 위쪽만 보므로 먼저 둔다. */
export const RANKED_SHOWN = 20;

/** 직접 잇는 이유(부름·이력·테스트 짝)가 하나도 없고 같은 폴더·같은 대상뿐인 파일은 곁 파일 — 기본으로 접는다. */
const DIRECT_REASONS = new Set(["node", "use", "coupled", "related:test_pair"]);
const isDirect = (r: NonNullable<ImpactGraph["ranked"]>[number]) => r.reasons.some((x) => DIRECT_REASONS.has(x));

function RankedName({ href, children }: { href?: string; children: ReactNode }) {
  const cls = "min-w-0 break-all text-sm text-fg";
  return href ? <AppLink to={href} className={`${cls} underline-offset-2 hover:underline`}>{children}</AppLink> : <span className={cls}>{children}</span>;
}

function RankedRows({ list, start }: { list: NonNullable<ImpactGraph["ranked"]>; start: number }) {
  const t = useT();
  const links = useFeatureLinks();
  return (
    <ol aria-label={t("code.impact.ranked")} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
      {list.map((r, i) => (
        <li key={`${r.sourceId}:${r.path}`} className="flex flex-col gap-1 px-3 py-2 fold:flex-row fold:items-center fold:justify-between fold:gap-3">
          {/* 행을 누르면 그 파일이 든 기능 페이지의 코드 위치로(QA-10) — 든 기능이 없으면 글 */}
          <RankedName href={links.file(`${r.source}:${r.path}`)}>
            <span className="mr-1.5 tabular-nums text-fg-muted">{start + i + 1}</span>{r.source} · {r.path}
          </RankedName>
          <span className="shrink-0 text-xs text-fg-secondary">{r.reasons.map((x) => rankReasonText(x)).join(" · ")}</span>
        </li>
      ))}
    </ol>
  );
}

export function RankedSection({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  const all = graph.ranked ?? [];
  const direct = all.filter((x) => isDirect(x)).slice(0, RANKED_SHOWN);
  const near = all.filter((r) => !isDirect(r)).slice(0, RANKED_SHOWN);
  if (direct.length === 0 && near.length === 0) { return null; }
  return (
    <Section title={t("code.impact.ranked")} count={direct.length}>
      {direct.length > 0 ? <RankedRows list={direct} start={0} /> : null}
      {near.length > 0 ? (
        <details className="group">
          <summary className={cn("cursor-pointer text-sm text-fg-secondary hover:text-fg", focusRing)}>{t("code.impact.ranked_near", { count: near.length })}</summary>
          <div className="mt-2"><RankedRows list={near} start={direct.length} /></div>
        </details>
      ) : null}
    </Section>
  );
}

export function CoupledSection({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  if (graph.coupled.length === 0) { return null; }
  const hidden = graph.coupled.filter((c) => !c.staticAlso).length;
  return (
    <Section title={t("code.impact.coupled")} count={graph.coupled.length}>
      <p className="text-xs text-fg-muted">{t("code.impact.coupled_note", { count: hidden })}</p>
      <ul aria-label={t("code.impact.coupled_list")} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
        {graph.coupled.map((c) => (
          <li key={`${c.source}:${c.path}`} className="flex flex-col gap-1 px-3 py-2 fold:flex-row fold:items-center fold:justify-between fold:gap-3">
            <span className="min-w-0 break-all text-sm text-fg">{c.source} · {c.path}</span>
            <span className="flex shrink-0 flex-wrap items-center gap-2 text-xs text-fg-secondary">
              <span className="tabular-nums">{t("code.impact.times", { count: c.support })} · {Math.round(c.confidence * 100)}%</span>
              {c.staticAlso ? <span>{t("code.impact.static_also")}</span> : <span className="text-warning">{t("code.impact.static_hidden")}</span>}
              <CertaintyBadge certainty="history" />
            </span>
          </li>
        ))}
      </ul>
    </Section>
  );
}

function PolicyRows({ list }: { list: ImpactGraph["policies"] }) {
  const t = useT();
  const links = useFeatureLinks();
  return (
    <ul className="flex flex-col gap-1">
      {list.map((p) => (
        <li key={p.cardId} className="flex items-center gap-2">
          <GradeBadge grade={p.grade} compact />
          {links.card(p.cardId) ? <AppLink to={links.card(p.cardId) ?? "/"} className="text-sm text-accent-text underline-offset-2 hover:underline">{p.title}</AppLink> : <span className="text-sm text-fg">{p.title}</span>}
          {p.method === "same_file" ? <span className="text-xs text-fg-muted">{t("code.impact.same_file")}</span> : null}
          {isConfirmed(p.status) ? null : <CandidateBadge />}
        </li>
      ))}
    </ul>
  );
}

/** 관련 정책 카드 — 확인한 것 먼저, 확인 전 후보는 접어 둔다(설계 §12.1). */
export function PoliciesSection({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  return (
    <Section title={t("code.impact.policies")} count={graph.policies.length}>
      {graph.policies.length === 0 ? <p className="text-sm text-fg-muted">{t("code.none")}</p>
        : <CandidateSplit items={graph.policies} confirmed={(p) => isConfirmed(p.status)} label={t("code.impact.policy_cards")} render={(list) => <PolicyRows list={list} />} />}
    </Section>
  );
}

/** 물어볼 사람(설계 §6.2 L7 askPeople): 영향 받는 파일의 이력 소유권을 사람별로 모은 상위 3명. */
export function PeopleSection({ graph }: { graph: ImpactGraph }) {
  const people = graph.askPeople ?? [];
  const t = useT();
  return (
    <Section title={t("code.impact.ask")} count={people.length}>
      {people.length === 0 ? <p className="text-sm text-fg-muted">{t("code.impact.ask_none")}</p> : (
        <ul aria-label={t("code.impact.ask_list")} className="flex flex-col gap-1">
          {people.map((p) => (
            <li key={p.identityId} className="flex flex-wrap items-baseline gap-x-2 text-sm">
              <span className="font-medium text-fg">{p.displayName}</span>
              <span className="text-xs text-fg-secondary tabular-nums">{t("code.impact.ask_meta", { files: p.files, share: Math.round(p.share * 100) })}</span>
              <span className="text-xs text-fg-muted">({windowLabel(p.window)})</span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

export function TestsSection({ graph, byId }: { graph: ImpactGraph; byId: Map<string, ImpactNode> }) {
  const { files, untested } = graph.tests;
  const t = useT();
  return (
    <Section title={t("code.impact.tests")}>
      <p className="text-sm text-fg-secondary">
        {t("code.impact.test_files")}<span className="tabular-nums">{files.length}</span>{t("code.impact.untested")}<span className="tabular-nums">{untested.length}</span>{untested.length > 0 ? " ⚠" : ""}
      </p>
      {untested.length > 0 ? (
        <ul aria-label={t("code.impact.untested_list")} className="flex flex-col gap-1 text-xs text-warning">
          {untested.map((id) => { const n = byId.get(id); return <li key={id} className="break-all">{n ? `${n.source} · ${n.symbol ?? n.path}` : id}</li>; })}
        </ul>
      ) : null}
      {files.length > 0 ? <NodeList nodes={files} label={t("code.impact.tests_in_scope")} /> : null}
    </Section>
  );
}

/** 보지 못한 것(설계 §5.3): 경로 위의 동적 연결 수 + 감지할 수 없는 것. 숨기지 않고 경고로 보인다. */
export function UnseenSection({ graph }: { graph: ImpactGraph }) {
  const counts = Object.entries(graph.unseen.counts).sort((a, b) => b[1] - a[1]);
  const t = useT();
  return (
    <Section title={t("code.overview.unseen")}>
      <div role="note" className="flex flex-col gap-2 rounded-xl bg-warning-subtle px-4 py-3 text-sm">
        {counts.length > 0 ? (
          <ul className="flex flex-col gap-1">
            {counts.map(([k, n]) => <li key={k}>⚠ {unseenKindText(k)} <span className="tabular-nums">{n}</span>{t("code.impact.unseen_suffix")}</li>)}
          </ul>
        ) : <p>{t("code.impact.unseen_none")}</p>}
        <p className="text-fg-secondary">{t("code.impact.undetectable", { list: graph.unseen.always.join(", ") })}</p>
      </div>
      {graph.unseen.items.length > 0 ? (
        <details className="text-sm">
          <summary className="cursor-pointer text-fg-secondary">{t("code.impact.unseen_items", { count: graph.unseen.items.length })}</summary>
          <ul className="mt-1 flex flex-col gap-1 text-xs text-fg-secondary">
            {graph.unseen.items.map((u, i) => <li key={i} className="break-all">{unseenKindText(u.kind)} · {u.source} · {u.path}{u.line ? `:${u.line}` : ""}{u.note ? ` — ${u.note}` : ""}</li>)}
          </ul>
        </details>
      ) : null}
    </Section>
  );
}

/** 내 예측과 비교: 맞힘 · 빠뜨림 · 과다. */
export function PredictionSection({ graph, prediction }: { graph: ImpactGraph; prediction?: string }) {
  const d = graph.prediction;
  const t = useT();
  if (!d || !prediction) { return null; }
  return (
    <Section title={t("code.impact.prediction")}>
      <p className="text-sm text-fg-secondary">“{prediction}”</p>
      <p className="text-sm text-fg">{t("code.impact.hits")}<b className="tabular-nums">{d.hits.length}</b>{t("code.impact.missed")}<b className="tabular-nums">{d.missed.length}</b>{t("code.impact.extra")}<b className="tabular-nums">{d.extra.length}</b></p>
      <ul className="flex flex-col gap-1 text-xs text-fg-secondary">
        {d.hits.map((h) => <li key={h.text}>✓ {h.text} — {t("code.impact.hit_places", { count: h.nodes.length })}</li>)}
        {d.extra.map((x) => <li key={x}>✕ {x} — {t("code.impact.extra_item")}</li>)}
        {d.missed.map((m) => <li key={m} className="break-all">… {t("code.impact.missed_item", { text: m })}</li>)}
      </ul>
      <p className="text-xs text-fg-muted">{t("code.impact.prediction_saved")}</p>
    </Section>
  );
}
