import type { ReactNode } from "react";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useT } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";
import { commitsIn } from "@/src/shared/lib/people";
import { useFeatureLinks } from "@/src/pages/features/links";
import type { AskPerson, ImpactGraph, ImpactNode } from "./api";

const SHOWN = 3;
/** 한눈에 칸 하나의 최소 폭 — 칸 수는 격자의 실제 폭으로(창 폭이 아니라) */
const TILE_MIN = 280;
const TILE_GRID: Record<number, string> = { 1: "grid-cols-1", 2: "grid-cols-2", 3: "grid-cols-3" };

/** 파일 단위로 한 번씩: "<저장소> · <파일명>" → 파일 대상 링크. */
function uniqueFiles(nodes: ImpactNode[]): Array<{ key: string; source: string; path: string }> {
  const seen = new Map<string, { key: string; source: string; path: string }>();
  for (const n of nodes) {
    const key = `${n.source}:${n.path}`;
    if (!seen.has(key)) { seen.set(key, { key, source: n.source, path: n.path }); }
  }
  return [...seen.values()];
}

function Tile({ title, count, children, wide }: { title: string; count: number; children?: ReactNode; wide?: boolean }) {
  return (
    <section aria-label={title} className={cn("flex min-w-0 flex-col gap-2 border border-line bg-canvas-elevated p-3", wide && "col-span-full")}>
      <h3 className="flex items-baseline justify-between gap-2 text-sm font-semibold text-fg-secondary">
        <span>{title}</span><span className="text-xl font-semibold tabular-nums text-fg">{count}</span>
      </h3>
      {children}
    </section>
  );
}

function Rows({ rows }: { rows: Array<{ key: string; label: ReactNode; meta?: string; href?: string }> }) {
  return (
    <ul className="flex flex-col gap-1 text-sm">
      {rows.map((r) => (
        <li key={r.key} className="flex min-w-0 items-baseline gap-2">
          {r.href ? <AppLink to={r.href} className="min-w-0 truncate text-fg underline-offset-2 hover:underline">{r.label}</AppLink> : <span className="min-w-0 truncate text-fg">{r.label}</span>}
          {r.meta ? <span className="shrink-0 text-xs text-fg-muted">{r.meta}</span> : null}
        </li>
      ))}
    </ul>
  );
}

/**
 * 한 사람 줄: 이름 + 왜(기간 안 커밋 수 · 마지막 수정 · 고친 파일 수). 순위가 아니라 물어볼 후보.
 * 바꾸는 파일에 이력이 없어 묶음의 기록상 담당을 보일 때는 기능 페이지와 같은 말("기록상 담당")만.
 */
function PersonRow({ p }: { p: AskPerson }) {
  const t = useT();
  const why = p.onRecord ? t("features.page.change.why_owner") : [
    p.commits ? commitsIn(p.window, p.commits) : "",
    p.lastAt ? t("code.impact.glance.people_last", { date: p.lastAt.slice(0, 10) }) : "",
    t("code.impact.glance.people_files", { files: p.files }),
  ].filter(Boolean).join(" · ");
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2">
      <span className="truncate text-sm text-fg">{p.displayName}</span>
      <span className="text-xs text-fg-secondary">{why}</span>
    </li>
  );
}

/** 사람 두 줄: 바꾸는 코드의 사람(CODEOWNERS 담당이 있으면 맨 위) / 영향받는 쪽 영역별 사람. */
function PeopleTile({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  const [measure, width] = useWidth();
  const change = graph.changePeople ?? [];
  const declared = graph.declaredOwners ?? [];
  const areas = graph.areaPeople ?? [];
  const ids = new Set([...change, ...areas.flatMap((a) => a.people)].map((p) => p.identityId));
  return (
    <Tile title={t("code.impact.glance.people")} count={ids.size + new Set(declared.map((d) => d.owner)).size} wide>
      <div ref={measure} className={cn("grid gap-3", fitCols(width, TILE_MIN, 12, 2) === 2 ? "grid-cols-2" : "grid-cols-1")}>
        <section aria-label={t("code.impact.glance.people_change")} className="flex min-w-0 flex-col gap-1.5">
          <div className="flex flex-wrap items-baseline gap-2">
            <h4 className="text-xs font-semibold text-fg-secondary">{t("code.impact.glance.people_change")}</h4>
            <span className="shrink-0 border border-line-subtle px-1 text-xs text-fg-muted">{t("code.impact.glance.scope_change")}</span>
          </div>
          <ul className="flex flex-col gap-1">
            {declared.map((d) => (
              <li key={`${d.source}:${d.owner}`} className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                <span className="truncate font-mono text-sm text-fg">{d.owner}</span>
                <span className="border border-line-subtle px-1 text-xs text-fg-secondary">{t("code.impact.glance.people_declared")}</span>
                <span className="truncate font-mono text-xs text-fg-muted">{d.pattern}</span>
              </li>
            ))}
            {change.map((p) => <PersonRow key={p.identityId} p={p} />)}
          </ul>
          {change.length === 0 && declared.length === 0 ? <p className="text-xs text-fg-muted">{t("code.impact.glance.people_none")}</p> : null}
        </section>
        <section aria-label={t("code.impact.glance.people_affected")} className="flex min-w-0 flex-col gap-1.5">
          <div className="flex flex-wrap items-baseline gap-2">
            <h4 className="text-xs font-semibold text-fg-secondary">{t("code.impact.glance.people_affected")}</h4>
            <span className="shrink-0 border border-line-subtle px-1 text-xs text-fg-muted">{t("code.impact.glance.scope_affected")}</span>
          </div>
          <ul className="flex flex-col gap-2">
            {areas.map((a) => (
              <li key={`${a.source}:${a.area}`} className="flex min-w-0 flex-col gap-0.5">
                <span className="flex min-w-0 items-baseline gap-2">
                  <span className="truncate font-mono text-xs text-fg">{a.area}</span>
                  <span className="shrink-0 text-xs text-fg-muted">{a.source} · {t("code.impact.glance.area_files", { count: a.files })}</span>
                </span>
                <ul className="flex flex-col gap-0.5 pl-3">{a.people.map((p) => <PersonRow key={p.identityId} p={p} />)}</ul>
              </li>
            ))}
          </ul>
          {areas.length === 0 ? <p className="text-xs text-fg-muted">{t("code.impact.glance.people_none")}</p> : null}
        </section>
      </div>
      <p className="text-xs text-fg-muted">{t("code.impact.glance.people_basis_git")}</p>
    </Tile>
  );
}

const fileName = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/**
 * 영향 한눈에(재설계 시안): 결과 맨 위에 다섯 칸 — 다른 서비스에서 부르는 곳(http) · 같은 표를 쓰는 곳(db) · 묶음(컴포넌트) · 규칙 · 신경 쓸 사람.
 * 아래 자세한 구역(호출자 깊이별 등)은 그대로 둔다.
 */
export function ImpactGlance({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  // 칸 수(1~3)는 창 폭이 아니라 이 격자의 실제 폭으로 — Witems 셸 안은 본문이 좁다
  const [measure, width] = useWidth();
  const nodes = [...graph.nodes, ...(graph.more ?? [])];
  const http = uniqueFiles(nodes.filter((n) => n.via?.kind === "http"));
  const db = uniqueFiles(nodes.filter((n) => n.via?.kind === "db" || n.via?.kind === "db_shared"));
  const comps = graph.stats.components;
  const links = useFeatureLinks();
  const fileRows = (list: typeof http) => list.slice(0, SHOWN).map((f) => ({ key: f.key, label: <span className="font-mono text-xs">{fileName(f.path)}</span>, meta: f.source, href: links.file(f.key) }));
  return (
    <div ref={measure} aria-label={t("code.impact.glance")} className={cn("grid gap-3", TILE_GRID[fitCols(width, TILE_MIN, 12, 3)])}>
      <PeopleTile graph={graph} />
      <Tile title={t("code.impact.glance.http")} count={http.length}><Rows rows={fileRows(http)} /></Tile>
      <Tile title={t("code.impact.glance.db")} count={db.length}><Rows rows={fileRows(db)} /></Tile>
      <Tile title={t("code.impact.glance.rules")} count={graph.policies.length}>
        <Rows rows={graph.policies.slice(0, SHOWN).map((p) => ({ key: p.cardId, label: p.title, href: links.card(p.cardId) }))} />
      </Tile>
      <Tile title={t("code.impact.glance.components")} count={comps.length}>
        <Rows rows={comps.slice(0, SHOWN).map((c) => { const cut = c.indexOf(" · "); return { key: c, label: cut < 0 ? c : c.slice(cut + 3), meta: cut < 0 ? undefined : c.slice(0, cut) }; })} />
      </Tile>
    </div>
  );
}
