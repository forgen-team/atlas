import { useMemo, useState } from "react";
import { Button, ErrorState, List, ListRow, ListSkeleton } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { formatTime } from "@/src/shared/lib/format";
import { useIncludeNoise } from "@/src/shared/lib/noise";
import { useImpactRun, type ImpactGraph, type ImpactNode, type ImpactRun } from "./api";
import { FailedRun } from "./FailedRun";
import { ImpactGlance } from "./ImpactGlance";
import { ImpactResultViews } from "./ImpactGraph";
import { CertaintyBadge, DepthGroups, NodeList } from "./NodeList";
import { edgeKindText } from "./labels";
import { CoupledSection, PeopleSection, PoliciesSection, PredictionSection, RankedSection, Section, SummarySection, TestsSection, UnseenSection } from "./ResultSections";

function StatLine({ graph }: { graph: ImpactGraph }) {
  const s = graph.stats;
  const t = useT();
  return (
    <p className="text-sm text-fg-secondary">
      {t("code.impact.stat_seeds")}<b className="tabular-nums text-fg">{s.seeds}</b>{t("code.impact.stat_nodes")}<b className="tabular-nums text-fg">{s.nodes}</b>
      {t("code.impact.stat_scope", { files: s.files, sources: s.sources })}{s.crossSources > 0 ? t("code.impact.stat_cross", { count: s.crossSources }) : ""}
      {s.folded ? t("code.impact.stat_folded", { count: s.folded }) : ""}
      {graph.truncated ? t("code.impact.stat_truncated") : ""}
    </p>
  );
}

function DiffNote({ graph }: { graph: ImpactGraph }) {
  const d = graph.diff;
  const t = useT();
  if (!d) { return null; }
  const missing = d.files.filter((f) => !f.inIndex).length;
  return (
    <p className="break-all text-xs text-fg-muted">
      {d.pr ? `PR #${d.pr.number} ${d.pr.title} · ` : ""}{d.source} {d.head} ← {d.base}{t("code.impact.diff_files", { count: d.files.length })}{missing > 0 ? t("code.impact.diff_missing", { count: missing }) : ""}
    </p>
  );
}

const ROLE_ORDER = ["code", "doc", "config", "data", "test", "generated", "asset", "submodule"] as const;
const NO_CODE_FILES_SHOWN = 20;

/** 코드가 바뀌지 않은 브랜치·PR(문서·설정만): 실패가 아니라 "코드 변경 없음"과 바뀐 파일. */
export function NoCodeResult({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  const nc = graph.noCodeChange;
  if (!nc) { return null; }
  const roles = ROLE_ORDER.filter((r) => nc.roles[r]).map((r) => `${t(`code.role.${r}`)} ${nc.roles[r]}`).join(" · ");
  const files = graph.diff?.files ?? [];
  const title = nc.unread ? t("code.impact.unread") : t("code.impact.no_code");
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2 border border-line p-4">
      <h3 className="text-base font-medium text-fg">{title}</h3>
      <p className="text-sm text-fg-secondary">{t("code.impact.no_code_files", { count: nc.files, roles })}</p>
      <p className="text-sm text-fg-muted">{nc.unread ? t("code.impact.unread_note", { count: nc.unread }) : t("code.impact.no_code_note")}</p>
      {files.length > 0 ? (
        <ul className="flex min-w-0 flex-col gap-1 text-xs text-fg-secondary">
          {files.slice(0, NO_CODE_FILES_SHOWN).map((f) => <li key={f.path} className="break-all">{f.status} {f.path}</li>)}
          {files.length > NO_CODE_FILES_SHOWN ? <li>…</li> : null}
        </ul>
      ) : null}
    </section>
  );
}

/** 접어 둔 노드 — 여러 곳이 쓰는 공용 표, 둘 다 읽기만 하는 표 이웃, 점수가 낮은 꼬리. 펼치면 그대로 보인다. */
function MoreNodes({ nodes }: { nodes: ImpactNode[] }) {
  const t = useT();
  if (nodes.length === 0) { return null; }
  return (
    <details className="rounded-xl border border-line px-3 py-2">
      <summary className="cursor-pointer text-sm text-fg-secondary">{t("code.impact.more_nodes", { count: nodes.length })}</summary>
      <div className="mt-2"><NodeList nodes={nodes} label={t("code.impact.folded_nodes")} /></div>
    </details>
  );
}

/** 노이즈로 뺀 파일 — 설정 › 노이즈 빼기에서 "테스트·생성 파일 포함"을 켜면(도구줄 칩) 보인다. */
function HiddenNoise({ graph }: { graph: ImpactGraph }) {
  const on = useIncludeNoise();
  const nodes = graph.hidden ?? [];
  const coupled = graph.hiddenCoupled ?? [];
  const t = useT();
  if (!on || nodes.length + coupled.length === 0) { return null; }
  return (
    <Section title={t("code.impact.hidden")} count={nodes.length + coupled.length}>
      {nodes.length > 0 ? <NodeList nodes={nodes} label={t("code.impact.hidden_files")} /> : null}
      {coupled.length > 0 ? (
        <ul aria-label={t("code.impact.hidden_coupled")} className="flex flex-col gap-1 text-xs text-fg-secondary">
          {coupled.map((c) => <li key={`${c.source}:${c.path}`} className="break-all">{c.source} · {c.path} — {t("code.impact.changed_with", { with: c.with, count: c.support })}</li>)}
        </ul>
      ) : null}
    </Section>
  );
}

const COMPONENTS_SHOWN = 8;

/**
 * 결과의 컴포넌트("저장소 · 이름") → 행 목록(제목 = 이름, meta = 저장소). 컴포넌트만 따로 보는 화면은 없다(지도를 없앴다).
 * 보조 정보라 주황 링크 문단으로 늘어놓지 않는다(점검 A5) — 처음 8개 + 더 보기.
 */
function ComponentsSection({ names }: { names: string[] }) {
  const [all, setAll] = useState(false);
  const t = useT();
  if (names.length === 0) { return null; }
  const shown = all ? names : names.slice(0, COMPONENTS_SHOWN);
  return (
    <Section title={t("code.impact.components")} count={names.length}>
      <List aria-label={t("code.impact.components_list")}>
        {shown.map((c) => {
          const cut = c.indexOf(" · ");
          const [source, name] = cut < 0 ? ["", c] : [c.slice(0, cut), c.slice(cut + 3)];
          return <ListRow key={c} title={name} meta={source || undefined} />;
        })}
      </List>
      {names.length > shown.length ? <div><Button onClick={() => setAll(true)}>{t("code.more_n", { count: names.length - shown.length })}</Button></div> : null}
    </Section>
  );
}

function Result({ ws, run }: { ws: string; run: ImpactRun }) {
  const graph = run.graph;
  const byId = useMemo(() => new Map<string, ImpactNode>([...(graph?.seeds ?? []), ...(graph?.nodes ?? [])].map((n) => [n.id, n])), [graph]);
  const t = useT();
  if (!graph) { return null; }
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex flex-col gap-1">
        <StatLine graph={graph} />
        <DiffNote graph={graph} />
        {graph.notes.map((n) => <p key={n} className="text-xs text-warning">{n}</p>)}
      </div>
      <ImpactGlance graph={graph} />
      <RankedSection graph={graph} />
      <SummarySection summary={run.summary} byId={byId} />
      <PredictionSection graph={graph} prediction={run.input.prediction} />
      <ComponentsSection names={graph.stats.components} />
      <PoliciesSection graph={graph} />
      <PeopleSection graph={graph} />
      <TestsSection graph={graph} byId={byId} />
      <UnseenSection graph={graph} />
      <Section title={t("code.impact.seeds")} count={graph.seeds.length}><NodeList nodes={graph.seeds} label={t("code.impact.seeds_list")} /></Section>
      <Section title={t("code.impact.callers")} count={graph.nodes.length}>
        {graph.nodes.length === 0 ? <p className="text-sm text-fg-muted">{t("code.impact.callers_none")}</p> : <DepthGroups nodes={graph.nodes} />}
        <MoreNodes nodes={graph.more ?? []} />
      </Section>
      {graph.uses.length > 0 ? (
        <Section title={t("code.impact.uses")} count={graph.uses.length}><NodeList nodes={graph.uses} label={t("code.impact.uses_list")} /></Section>
      ) : null}
      {(graph.related ?? []).length > 0 ? (
        <Section title={t("code.impact.related")} count={graph.related?.length}>
          <p className="text-xs text-fg-muted">{t("code.impact.related_note")}</p>
          <NodeList nodes={graph.related ?? []} label={t("code.impact.related_list")} />
        </Section>
      ) : null}
      <CoupledSection graph={graph} />
      <HiddenNoise graph={graph} />
    </div>
  );
}

/** 결과 `?run=<id>`: 분석 중이면 진행 표시(1초마다 다시 읽음), 실패면 이유. */
/** 기능 페이지 안 결과에서 처음 보이는 직접 영향 줄 수 — 나머지는 '전체 결과'에 접는다. */
const COMPACT_DIRECT = 5;

/** 기능 페이지가 주는 이름: 결과 머리(누른 고칠 곳·대상), 한 곳의 업무 이름(없으면 null). */
export interface CompactNames {
  title: (run: ImpactRun) => string;
  nameOf: (node: ImpactNode) => string | null;
}

/** 같은 업무 이름의 직접 영향 묶음(이름이 없으면 파일마다 한 묶음). */
interface DirectGroup { key: string; name: string | null; file: string; nodes: ImpactNode[] }

/** 직접 영향을 업무 이름으로 묶는다 — 처음 나온 순서대로. */
export function groupDirect(nodes: ImpactNode[], nameOf: (n: ImpactNode) => string | null): DirectGroup[] {
  const out: DirectGroup[] = [];
  const at = new Map<string, number>();
  for (const n of nodes) {
    const name = nameOf(n);
    const key = name ? `name:${name}` : `file:${n.source}:${n.path}`;
    const i = at.get(key);
    if (i === undefined) {
      at.set(key, out.length);
      out.push({ key, name, file: n.path.split("/").pop() ?? n.path, nodes: [n] });
    } else {
      out[i]!.nodes.push(n);
    }
  }
  return out;
}

/**
 * 묶은 한 줄: 업무 이름(없으면 파일 이름을 작게) · 함수 N개, 이어진 방식 — 펼치면 함수마다 저장소·파일:줄.
 * 이어진 방식(HTTP 호출·저장소 넘음)은 이름과 뭉쳐 읽히지 않게 테두리 꼬리표로 따로(감사 S10).
 */
function CompactGroupRow({ group }: { group: DirectGroup }) {
  const t = useT();
  const kinds = [...new Set(group.nodes.flatMap((n) => (n.via ? [edgeKindText(n.via.kind), ...(n.via.cross ? [t("code.impact.cross_tag")] : [])] : [])))];
  return (
    <li>
      <details className="group">
        <summary className="flex min-h-touch min-w-0 cursor-pointer items-center gap-3 px-3 py-1 hover:bg-canvas-hover">
          {group.name
            ? <span className="min-w-0 truncate text-sm font-semibold text-fg">{group.name}</span>
            : <span className="min-w-0 truncate text-xs text-fg-muted">{group.file}</span>}
          {group.nodes.length > 1 ? <span className="shrink-0 text-xs text-fg-secondary">{t("code.impact.compact_fns", { count: group.nodes.length })}</span> : null}
          <span className="flex min-w-0 flex-1 items-center gap-1 overflow-hidden">
            {kinds.map((k) => <span key={k} className="shrink-0 whitespace-nowrap border border-line-subtle px-1 text-xs text-fg-secondary">{k}</span>)}
          </span>
          <span aria-hidden="true" className="shrink-0 text-xs text-fg-muted group-open:rotate-90">▸</span>
        </summary>
        <ul className="flex flex-col gap-2 px-3 pb-2 text-xs text-fg-secondary">
          {group.nodes.map((node) => {
            const fn = node.symbol ? node.symbol.slice(node.symbol.indexOf("#") + 1) : null;
            const v = node.via;
            return (
              <li key={node.id} className="flex flex-col gap-1">
                {fn ? <span className="font-mono text-fg">{fn}</span> : null}
                <span className="break-all">{node.source} · {node.path}{node.line ? `:${node.line}` : ""}</span>
                {v?.detail ? <span className="break-all text-fg-muted">{v.detail}</span> : null}
                {v ? <CertaintyBadge certainty={v.certainty} /> : null}
              </li>
            );
          })}
        </ul>
      </details>
    </li>
  );
}

/** 기능 페이지 안 짧은 결과: 머리(사람이 읽는 이름 · 날짜) + 한 줄 요약 + 직접 영향(업무 이름으로 묶어 몇 줄), 나머지(깊이 2+·근거 구역)는 접힘. 주소는 안 바꾼다. */
function CompactResult({ ws, run, names }: { ws: string; run: ImpactRun; names: CompactNames }) {
  const t = useT();
  const graph = run.graph;
  if (!graph) { return null; }
  const direct = graph.nodes.filter((n) => n.depth <= 1);
  const groups = groupDirect(direct, names.nameOf);
  // 머리는 묶은 줄 수, 곳 수가 다르면 괄호로
  const label = groups.length === direct.length
    ? t("code.impact.compact_direct", { count: groups.length })
    : t("code.impact.compact_direct_places", { count: groups.length, places: direct.length });
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <StatLine graph={graph} />
      {groups.length > 0 ? (
        <div className="flex flex-col gap-1">
          <h4 className="text-xs font-semibold text-fg-secondary">{label}</h4>
          <ul aria-label={label} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
            {groups.slice(0, COMPACT_DIRECT).map((g) => <CompactGroupRow key={g.key} group={g} />)}
          </ul>
        </div>
      ) : null}
      <details className="rounded-xl border border-line px-3 py-2">
        <summary className="cursor-pointer text-sm text-fg-secondary">{t("code.impact.compact_all", { count: graph.nodes.length })}</summary>
        <div className="mt-3 flex flex-col gap-3">
          <p className="break-all text-xs text-fg-muted">{run.label}</p>
          <ImpactResultViews local run={run} list={<Result ws={ws} run={run} />} />
        </div>
      </details>
    </div>
  );
}

/** 대상 이름 속 40자 커밋 해시는 앞 7자로(전체는 title) — 범위 대상 "저장소 a..b" 가 두 줄을 넘기지 않게. */
export function shortShas(name: string): string {
  return name.replace(/\b([0-9a-f]{7})[0-9a-f]{33}\b/g, "$1");
}

/** 머리줄 `이름 · 시각` — 이름이 비면 시각만(앞에 구분점이 홀로 남지 않게). */
function HeadLine({ name, at }: { name: string; at: string }) {
  const short = shortShas(name);
  return (
    <p className="break-all text-sm text-fg-secondary" title={short !== name ? name : undefined}>
      {short ? `${short} · ` : ""}<span className="whitespace-nowrap">{formatTime(at)}</span>
    </p>
  );
}

/** compact: 기능 페이지 안 짧은 보기 — 코드 이름 대신 그 페이지가 준 이름을 쓴다. noHead: 대상·시각을 이미 말하는 화면(변경 기록 상세) 안에서는 머리줄을 뺀다. */
export function ResultView({ ws, runId, compact, noHead }: { ws: string; runId: string; compact?: CompactNames; noHead?: boolean }) {
  const q = useImpactRun(ws, runId);
  const t = useT();
  if (q.isLoading) { return <ListSkeleton rows={5} />; }
  if (q.error && !q.data) { return <ErrorState description={describeError(q.error)} onRetry={() => void q.refetch()} />; }
  const run = q.data;
  if (!run) { return null; }
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {/* 긴 대상 목록은 아무 데서나 줄바꿈해도 되지만 날짜·시각은 한 덩이로(QA-30 "26. 11. 3" / "0. 오후 7:09"). */}
      {noHead ? null : <HeadLine name={compact ? compact.title(run) : run.label} at={run.createdAt} />}
      {run.state === "queued" || run.state === "running" ? (
        <div role="status" className="flex flex-col gap-2"><p className="text-sm text-fg">{t("code.impact.analyzing")}</p><ListSkeleton rows={3} /></div>
      ) : run.state === "failed" ? (
        <FailedRun run={run} />
      ) : run.graph?.noCodeChange ? <NoCodeResult graph={run.graph} />
        : compact ? <CompactResult ws={ws} run={run} names={compact} /> : <ImpactResultViews run={run} list={<Result ws={ws} run={run} />} />}
    </div>
  );
}
