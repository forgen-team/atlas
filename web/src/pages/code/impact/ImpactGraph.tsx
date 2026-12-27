import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { Chip } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import type { ImpactGraph as Graph, ImpactRun } from "./api";
import { edgeKindText, rankReasonText } from "./labels";
import { CertaintyBadge } from "./NodeList";
import { GRAPH_LIMIT, PER_COLUMN, REASONS, buildImpactGraph, evidencePath, type GraphFile, type GraphModel } from "./impactGraphModel";

const LazyCanvas = lazy(() => import("./ImpactGraphCanvas"));

function Legend() {
  const t = useT();
  return (
    <ul aria-label={t("code.igraph.legend")} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-secondary">
      {Object.entries(REASONS).map(([k, v]) => (
        <li key={k} className="inline-flex items-center gap-2">
          <span aria-hidden="true" className="inline-block h-3 w-3 rounded-sm" style={{ background: v.color }} />{t(v.label)}
        </li>
      ))}
      <li className="inline-flex items-center gap-2">
        <svg width="20" height="6" aria-hidden="true"><line x1="0" y1="3" x2="20" y2="3" stroke="currentColor" strokeWidth="2" /></svg>{t("code.cert.static")}
      </li>
      <li className="inline-flex items-center gap-2">
        <svg width="20" height="6" aria-hidden="true"><line x1="0" y1="3" x2="20" y2="3" stroke="currentColor" strokeWidth="2" strokeDasharray="5 4" /></svg>{t("code.igraph.dashed")}
      </li>
      <li>{t("code.igraph.weight")}</li>
    </ul>
  );
}

/** 누른 파일의 근거: 이유(먼저 볼 파일 점수의 이유) · 바꾼 파일에서 온 경로 · 연결 종류와 확실성. */
function FileDetail({ file, model }: { file: GraphFile; model: GraphModel }) {
  const t = useT();
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <p className="break-all text-sm font-medium text-fg">{file.name}</p>
        <p className="break-all text-xs text-fg-secondary">{file.source} · {file.path}</p>
        <p className="text-xs text-fg-secondary">
          {file.seed ? t("code.igraph.seed") : t(REASONS[file.reason].label)}
          {file.ranked ? t("code.igraph.score", { score: file.ranked.score.toFixed(2), reasons: file.ranked.reasons.map((r) => rankReasonText(r)).join(" · ") }) : ""}
          {file.folded ? t("code.igraph.folded") : ""}
        </p>
      </div>
      {file.nodes.length > 0 ? (
        <ul aria-label={t("code.igraph.evidence")} className="flex flex-col divide-y divide-line-subtle rounded-lg border border-line">
          {file.nodes.map((n) => (
            <li key={n.id} className="flex flex-col gap-1 px-2.5 py-2">
              <span className="break-all text-xs font-medium text-fg">{n.symbol ? n.symbol.slice(n.symbol.indexOf("#") + 1) : t("code.igraph.whole_file")}{n.line ? `:${n.line}` : ""}</span>
              {n.via ? (
                <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-secondary">
                  {edgeKindText(n.via.kind)}{n.via.cross ? t("code.impact.cross") : ""}<CertaintyBadge certainty={n.via.certainty} />
                </span>
              ) : null}
              {n.via?.detail ? <span className="break-all text-xs text-fg-muted">{n.via.detail}</span> : null}
              {n.via ? (
                <span className="break-all text-xs text-fg-muted">{t("code.igraph.path", { path: evidencePath(n, model.byId).map((p) => (p.symbol ? p.symbol.slice(p.symbol.indexOf("#") + 1) : p.path.split("/").pop())).join(" → ") })}</span>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {file.coupled.map((c) => (
        <p key={c.with} className="break-all text-xs text-fg-secondary">{t("code.igraph.coupled", { with: c.with, count: c.support, pct: Math.round(c.confidence * 100) })}{c.staticAlso ? "" : t("code.igraph.static_hidden")}</p>
      ))}
    </div>
  );
}

/** 층 그래프: 왼쪽 → 오른쪽 깊이 열, 누르면 아래 패널에 근거. */
export function ImpactLayerGraph({ graph }: { graph: Graph }) {
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const [selected, setSelected] = useState<string | null>(null);
  const t = useT();
  const model = useMemo(() => buildImpactGraph(graph, expanded, t), [graph, expanded, t]);
  const onToggle = useCallback((column: string, open: boolean) => setExpanded((prev) => {
    if (prev.has(column) === open) { return prev; }
    const next = new Set(prev);
    if (open) { next.add(column); } else { next.delete(column); }
    return next;
  }), []);
  const file = selected ? model.files.get(selected) : undefined;
  // 근거 패널이 캔버스 아래라, 고르면 패널이 보이게 굴린다.
  const aside = useRef<HTMLElement>(null);
  useEffect(() => { if (selected) { aside.current?.scrollIntoView?.({ block: "nearest" }); } }, [selected]);
  return (
    <section aria-label={t("code.igraph.label")} className="flex min-w-0 flex-col gap-2">
      <p className="text-xs text-fg-muted">
        {t("code.igraph.intro", { count: model.total })}
        {model.collapsible ? t("code.igraph.collapsible", { limit: GRAPH_LIMIT, per: PER_COLUMN }) : ""}
      </p>
      {/* 목록 첫 줄 '파일 n'(서버 stats: 직접 변경·영향 노드의 파일)과 그래프 '파일 m'(그 밖 열까지)의 단위를 맞춰 읽게(QA-30). */}
      {model.total > graph.stats.files ? <p className="text-xs text-fg-muted">{t("code.igraph.units", { listed: graph.stats.files, extra: model.total - graph.stats.files })}</p> : null}
      {graph.truncated ? <p className="text-xs text-warning">{t("code.igraph.truncated")}</p> : null}
      {/* 본문이 wide(896px)라 옆 패널(320px)을 두면 캔버스가 좁아져 오른쪽 열이 잘린다 — 근거 패널은 늘 아래(QA-30). */}
      <div className="grid min-w-0 gap-3">
        <div className="h-[clamp(420px,68vh,860px)] min-w-0 overflow-hidden rounded-lg border border-line">
          <Suspense fallback={<div role="status" aria-label={t("code.graph.loading")} className="h-full w-full animate-pulse bg-canvas-subtle" />}>
            <LazyCanvas model={model} selected={selected} onSelect={setSelected} onToggle={onToggle} />
          </Suspense>
        </div>
        <aside ref={aside} aria-label={t("code.igraph.selected")} className="min-w-0 rounded-lg border border-line p-3">
          {file ? <FileDetail file={file} model={model} /> : <p className="text-sm text-fg-muted">{t("code.igraph.pick_hint")}</p>}
        </aside>
      </div>
      <Legend />
    </section>
  );
}

type View = "list" | "graph";

/**
 * 목록 ↔ 층 그래프 전환(?view=graph). 기본은 목록 — 결과가 있을 때만 토글이 보인다.
 * local 이면 주소를 건드리지 않는다(기능 페이지 안 결과 — 셸의 주소 이동은 맨 위로 스크롤한다).
 */
export function ImpactResultViews({ run, list, local = false }: { run: ImpactRun; list: ReactNode; local?: boolean }) {
  const [params, setParams] = useSearchParams();
  const fromUrl: View = params.get("view") === "graph" ? "graph" : "list";
  const [mine, setMine] = useState<View>(fromUrl);
  const view: View = local ? mine : fromUrl;
  const graph = run.graph;
  const t = useT();
  if (!graph || (graph.seeds.length === 0 && graph.nodes.length === 0)) { return <>{list}</>; }
  const pick = (v: View) => local ? setMine(v) : setParams((p) => {
    const next = new URLSearchParams(p);
    if (v === "graph") { next.set("view", "graph"); } else { next.delete("view"); }
    return next;
  }, { replace: true });
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div role="group" aria-label={t("code.igraph.views")} className="flex gap-2">
        <Chip selected={view === "list"} onSelectedChange={() => pick("list")}>{t("code.igraph.list")}</Chip>
        <Chip selected={view === "graph"} onSelectedChange={() => pick("graph")}>{t("code.igraph.graph")}</Chip>
      </div>
      {view === "graph" ? <ImpactLayerGraph graph={graph} /> : list}
    </div>
  );
}
