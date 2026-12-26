import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Disclosure, EmptyState, ErrorState, ListSkeleton, SegmentedControl, SegmentedControlItem } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useScreenTitle } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { featureHref, useFeatureMap, useFeatures, type Feature, type FeatureGroup, type FeatureMap, type MapLink, type MapLinkKind } from "../api";
import { groupHref } from "../FeatureGroups";
import { useStructure, type Box } from "./structureApi";
import { appFeatureMap } from "./structureModel";
import { StructureMapView } from "./StructureMapView";
import { FeatureMapBoard, KIND_COLOR, KIND_DASH, featureKey, groupKey, type BoardFocus, type BoardLine } from "./FeatureMapBoard";
import {
  KINDS, degrees, edgeId, evidenceOf, featureEdges, fileLabel, fromEnd, groupEdges, linksByNeighbor, membersOf, regionId, toEnd,
  type Evidence, type GroupEdge,
} from "./featureMapModel";

/**
 * 기능 지도 `/map` — 두 단계(2026-12-18 오너: "맨 위 단계가 구조 지도이고, 앱 상자를 두 번 누르면 그 앱 안으로 들어가 지금의 기능 지도").
 * `/map`: 구조 지도(StructureMapView). `/map?app=<저장소 id>`: 그 앱에 파일이 있는 기능만 놓은 기능 지도 — 위 줄의 [구조 지도]로 돌아온다.
 * 기능 지도(2026-12-17 오너: "큰 기능 단위로 어떻게 이어져 있는지 보는 전체 지도", 묶음 단위 + 펼치기, 코드 근거만).
 * 오너 교정(같은 날): "그래도 기능 단위로는 보여야" — 처음부터 묶음 영역 안에 기능을 다 놓는다.
 * 왼쪽: 보드 — 기능을 누르면 그 기능이 다른 기능(다른 묶음 포함)과 이어진 선, 묶음 머리를 누르면 이어진 묶음 선. 선은 코드가 보여 주는 연결만.
 * 오른쪽: 연결 근거 — 어떤 표·화면·이벤트로 이어졌는지.
 */
export function FeatureMapPage() {
  const t = useT();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const appId = params.get("app");
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const structure = useStructure(ws);
  const map = useFeatureMap(appId ? ws : null);
  const list = useFeatures(appId ? ws : null);
  const app = appId ? structure.data?.nodes.find((n) => n.sourceId === appId && n.kind !== "db") : undefined;
  useScreenTitle(appId ? (app ? t("features.map.app_title", { name: app.name }) : t("features.map.title")) : t("features.structure.title"));
  if (isLoading || structure.isLoading || map.isLoading || list.isLoading) { return <ListSkeleton rows={6} />; }
  const failed = error ?? structure.error ?? map.error ?? list.error;
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void structure.refetch(); void map.refetch(); void list.refetch(); }} description={describeError(failed)} />; }
  if (!workspace || !ws) { return <SetupEmpty to="/settings/collect" />; }
  // 앱 안으로: 주소에 남겨 뒤로 가기로 구조 지도에 돌아온다
  const enter = (box: Box) => navigate(`/map?app=${encodeURIComponent(box.sourceId)}`);
  if (!appId) {
    return structure.data && structure.data.nodes.length > 0 ? <StructureMapView ws={ws} data={structure.data} onEnter={enter} /> : (
      <EmptyState title={t("features.structure.empty")} action={<Button asChild variant="secondary"><AppLink to="/settings/collect">{t("features.structure.empty_action")}</AppLink></Button>} />
    );
  }
  const crumbs = <Crumbs name={app?.name ?? appId} boxId={app?.id ?? null} />;
  const scoped = appFeatureMap(app?.source ?? "", list.data?.features ?? [], list.data?.groups ?? [], map.data ?? { groups: [], links: [], shared: [] });
  if (!map.data || scoped.groups.length === 0) {
    return (
      <div className="flex min-w-0 flex-col gap-4">
        {crumbs}
        <EmptyState
          title={t("features.map.empty.title")}
          description={t("features.map.empty.description")}
          action={<Button asChild variant="secondary"><AppLink to="/">{t("features.map.empty.action")}</AppLink></Button>}
        />
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col gap-4">
      {crumbs}
      <MapView key={appId} map={scoped.map} groups={scoped.groups} features={scoped.features} />
    </div>
  );
}

/** 지도 단계: 구조 지도 › 지금 앱. [구조 지도]가 위로 돌아오는 길이다. */
function Crumbs({ name, boxId }: { name: string; boxId: string | null }) {
  const t = useT();
  const [params] = useSearchParams();
  const up = new URLSearchParams();
  if (boxId) { up.set("s", boxId); }
  const change = params.get("change");
  if (change) { up.set("change", change); }
  const href = `/map${up.size > 0 ? `?${up.toString()}` : ""}`;
  return (
    <nav aria-label={t("features.structure.crumbs")}>
      <ol className="flex min-w-0 items-center gap-2 text-sm">
        <li><AppLink to={href} className={cn("text-accent hover:underline", focusRing)}>{t("features.structure.title")}</AppLink></li>
        <li aria-hidden="true" className="text-fg-muted">›</li>
        <li aria-current="page" className="min-w-0 truncate font-semibold text-fg">{name}</li>
      </ol>
    </nav>
  );
}

/** 묶음 머리에 보일 이웃 묶음 이름(강한 것 먼저 셋). */
const NEIGHBORS_SHOWN = 3;
/** 처음 화면에서 묶음마다 그릴 이웃 수 */
const OVERVIEW_PER_GROUP = 2;
/** 묶음 사이 선 굵기: 기능 쌍 수에 따라 1.5 ~ 5 */
const groupWidth = (strength: number, max: number) => 1.5 + 3.5 * Math.sqrt(strength / Math.max(1, max));

function MapView({ map, groups, features }: { map: FeatureMap; groups: FeatureGroup[]; features: Feature[] }) {
  const t = useT();
  const [params, setParams] = useSearchParams();
  const byFeature = useMemo(() => new Map(features.map((f) => [f.id, f])), [features]);
  const groupName = useMemo(() => new Map(groups.map((g) => [g.id, g.name])), [groups]);
  const edges = useMemo(() => groupEdges(map), [map]);
  const degree = useMemo(() => degrees(map), [map]);
  const fid = params.get("f");
  const gid = params.get("g");
  const pickedFeature = fid && byFeature.has(fid) ? fid : null;
  const pickedGroup = !pickedFeature && gid && groupName.has(gid) ? gid : null;
  // 묶음만 보기(사용자가 처음 고른 "묶음 단위 + 펼치기") — 기능을 고른 채면 기능이 보여야 하므로 펼친다
  const collapsed = params.get("view") === "groups" && !pickedFeature;
  const setView = (v: string) => {
    const next = new URLSearchParams(params);
    if (v === "groups") { next.set("view", "groups"); next.delete("f"); } else { next.delete("view"); }
    setParams(next, { replace: true });
  };

  const select = (key: "f" | "g", id: string | null) => {
    const next = new URLSearchParams(params);
    next.delete("f");
    next.delete("g");
    if (id) { next.set(key, id); }
    setParams(next, { replace: true });
  };
  const onFeature = (id: string) => select("f", pickedFeature === id ? null : id);
  const onGroup = (id: string) => select("g", pickedGroup === id ? null : id);

  const board = useMemo(() => groups.map((g) => {
    const near = linksByNeighbor(map, g.id).filter((n) => n.group !== g.id).slice(0, NEIGHBORS_SHOWN);
    return {
      group: g,
      members: membersOf(g),
      neighbors: near.length > 0 ? t("features.map.neighbors", { names: near.map((n) => groupName.get(n.group) ?? n.group).join(", ") }) : "",
    };
  }), [groups, map, groupName, t]);

  // Esc 로 고른 것을 푼다(초점이 어디 있든)
  const picked = Boolean(pickedFeature || pickedGroup);
  const clearRef = useRef(() => select("f", null));
  clearRef.current = () => select("f", null);
  useEffect(() => {
    if (!picked) { return; }
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape" && !e.defaultPrevented) { clearRef.current(); } };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [picked]);

  const featureView = useMemo(() => (pickedFeature ? featureEdges(map, pickedFeature) : null), [map, pickedFeature]);
  const groupView = useMemo(() => (pickedGroup ? linksByNeighbor(map, pickedGroup).filter((n) => n.group !== pickedGroup) : null), [map, pickedGroup]);

  const focus: BoardFocus | null = featureView && pickedFeature
    ? { kind: "feature", id: pickedFeature, near: new Map(featureView.edges.filter((e) => byFeature.has(e.other)).map((e) => [e.other, e.kinds])) }
    : groupView && pickedGroup ? { kind: "group", id: pickedGroup, near: new Set(groupView.map((n) => n.group)) } : null;

  const lines = useMemo<BoardLine[]>(() => {
    if (featureView && pickedFeature) {
      return featureView.edges.map((e) => ({
        from: featureKey(pickedFeature),
        to: byFeature.has(e.other) ? featureKey(e.other) : groupKey(e.other.slice(regionId("").length)),
        kinds: e.kinds,
        arrowTo: e.out,
        arrowFrom: e.in,
        width: 1.25,
      }));
    }
    if (groupView && pickedGroup) {
      const max = groupView[0]?.strength ?? 1;
      return groupView.map((n) => {
        const e = edges.find((x) => x.id === edgeId(pickedGroup, n.group));
        const forward = e ? (e.a === pickedGroup ? e.forward : e.backward) : 0;
        const backward = e ? (e.a === pickedGroup ? e.backward : e.forward) : 0;
        return { from: groupKey(pickedGroup), to: groupKey(n.group), kinds: e?.kinds ?? { table: 0, screen: 0, event: 0 }, arrowTo: forward > 0, arrowFrom: backward > 0, width: groupWidth(n.strength, max) };
      });
    }
    // 아무것도 안 골랐을 때: 묶음마다 가장 강한 이웃 둘만 옅게 — 전체 이어짐을 처음부터 보이되 거미줄은 피한다
    const max = edges[0]?.strength ?? 1;
    const per = new Map<string, number>();
    const out: BoardLine[] = [];
    for (const e of edges) {
      const ca = per.get(e.a) ?? 0;
      const cb = per.get(e.b) ?? 0;
      if (ca >= OVERVIEW_PER_GROUP && cb >= OVERVIEW_PER_GROUP) { continue; }
      per.set(e.a, ca + 1);
      per.set(e.b, cb + 1);
      out.push({ from: groupKey(e.a), to: groupKey(e.b), kinds: e.kinds, arrowTo: e.forward > 0, arrowFrom: e.backward > 0, width: groupWidth(e.strength, max), faint: true });
    }
    return out;
  }, [featureView, groupView, pickedFeature, pickedGroup, byFeature, edges]);

  return (
    <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_24rem]">
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
          <p className="text-sm text-fg-secondary">{t("features.map.summary", { features: features.length, groups: groups.length })}</p>
          <SegmentedControl aria-label={t("features.map.view")} value={collapsed ? "groups" : "features"} onValueChange={setView}>
            <SegmentedControlItem value="features">{t("features.map.view_features")}</SegmentedControlItem>
            <SegmentedControlItem value="groups">{t("features.map.view_groups")}</SegmentedControlItem>
          </SegmentedControl>
        </div>
        <Legend overview={!pickedFeature && !pickedGroup} />
        <FeatureMapBoard groups={board} byFeature={byFeature} degree={degree} focus={focus} lines={lines} onFeature={onFeature} onGroup={onGroup} collapsed={collapsed} />
        {map.shared.length > 0 ? (
          <p className="text-xs text-fg-muted">{t("features.map.shared", { names: listNames(t, map.shared.map((s) => s.name), 6) })}</p>
        ) : null}
      </div>
      <EvidencePanel edges={edges} groupName={groupName} byFeature={byFeature}
        feature={pickedFeature ? { id: pickedFeature, links: featureView?.links ?? [] } : null}
        group={pickedGroup ? { id: pickedGroup, neighbors: groupView ?? [] } : null}
        onClear={() => select("f", null)} />
      {pickedFeature || pickedGroup ? (
        // 좁은 폭에서는 근거 칸이 지도 아래에 있어 고른 것이 보이지 않는다 — 아래에 고른 것과 근거로 가는 줄을 띄운다.
        <div className="sticky bottom-0 z-20 flex items-center gap-3 border-t border-line bg-canvas-elevated px-4 py-2 xl:hidden">
          <span className="min-w-0 flex-1 truncate text-sm font-semibold text-fg">
            {pickedFeature ? (byFeature.get(pickedFeature)?.name ?? pickedFeature) : t("features.map.evidence_group", { name: groupName.get(pickedGroup ?? "") ?? "" })}
          </span>
          <Button variant="secondary" size="sm" onClick={() => document.getElementById("feature-map-evidence")?.scrollIntoView({ behavior: "smooth", block: "start" })}>
            {t("features.map.see_evidence")}
          </Button>
          <Button variant="ghost" size="sm" onClick={() => select("f", null)}>{t("features.map.clear")}</Button>
        </div>
      ) : null}
    </div>
  );
}

const KIND_DOT: Record<MapLinkKind, string> = { table: "bg-success", screen: "bg-accent", event: "bg-warning" };

function Legend({ overview }: { overview: boolean }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-1">
      <ul aria-label={t("features.map.legend")} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-secondary">
        {KINDS.map((k) => (
          <li key={k} className="flex items-center gap-1">
            <svg aria-hidden="true" width="20" height="8" className="shrink-0">
              <line x1="0" y1="4" x2="20" y2="4" stroke={KIND_COLOR[k]} strokeWidth="2" strokeDasharray={KIND_DASH[k]} />
            </svg>
            <span className="font-semibold text-fg">{t(`features.map.kind.${k}`)}</span>
            <span>{t(`features.map.kind_desc.${k}`)}</span>
          </li>
        ))}
        <li className="flex items-center gap-1">
          <span aria-hidden="true" className="border border-line px-1 tabular-nums text-fg-muted">12</span>
          <span>{t("features.map.count_note")}</span>
        </li>
      </ul>
      <p className="text-xs text-fg-muted">{t(overview ? "features.map.line_note_overview" : "features.map.line_note", { count: OVERVIEW_PER_GROUP })}</p>
    </div>
  );
}

function listNames(t: ReturnType<typeof useT>, names: string[], max: number): string {
  const head = names.slice(0, max).join(", ");
  return names.length > max ? t("features.map.and_more", { names: head, count: names.length - max }) : head;
}

interface Names { groupName: Map<string, string>; byFeature: Map<string, Feature> }

interface PanelProps extends Names {
  edges: GroupEdge[];
  feature: { id: string; links: MapLink[] } | null;
  group: { id: string; neighbors: Array<{ group: string; links: MapLink[]; strength: number }> } | null;
  onClear: () => void;
}

/** 오른쪽 근거 칸: 고른 기능의 나가는·들어오는 연결 / 고른 묶음의 이웃 묶음 / 아무것도 안 골랐으면 묶음 사이 연결 전체. */
function EvidencePanel({ edges, feature, group, onClear, ...names }: PanelProps) {
  const t = useT();
  const name = (g: string) => names.groupName.get(g) ?? g;
  const f = feature ? names.byFeature.get(feature.id) : undefined;
  const title = feature ? (f?.name ?? feature.id) : group ? t("features.map.evidence_group", { name: name(group.id) }) : t("features.map.evidence");
  return (
    <section aria-labelledby="feature-map-evidence"
      className="flex min-w-0 flex-col self-start border border-line bg-canvas-elevated xl:sticky xl:top-16 xl:max-h-[calc(100vh-5rem)] xl:overflow-y-auto">
      <div className="flex items-start justify-between gap-2 border-b border-line px-4 py-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2 id="feature-map-evidence" className="scroll-mt-28 truncate text-sm font-semibold text-fg" title={title}>{title}</h2>
          {feature && f ? (
            <AppLink to={featureHref(feature.id)} className={cn("self-start text-xs text-accent hover:underline", focusRing)}>{t("features.map.open_feature")}</AppLink>
          ) : group ? (
            <AppLink to={groupHref(group.id)} className={cn("self-start text-xs text-accent hover:underline", focusRing)}>{t("features.map.all_features", { name: name(group.id) })}</AppLink>
          ) : null}
        </div>
        {feature || group ? <Button variant="ghost" size="sm" onClick={onClear}>{t("features.map.clear")}</Button> : null}
      </div>
      <div className="flex flex-col px-4 pb-3">
        {feature ? (
          <FeatureEvidence id={feature.id} links={feature.links} {...names} />
        ) : group ? (
          group.neighbors.map((n) => (
            <Disclosure key={n.group} title={t("features.map.between", { a: name(group.id), b: name(n.group) })} meta={t("features.map.pairs", { count: n.strength })}>
              <Directions links={n.links} a={group.id} b={n.group} name={name} {...names} />
            </Disclosure>
          ))
        ) : (
          <>
            {edges.length > 0 ? <p className="py-3 text-sm text-fg-secondary">{t("features.map.pick")}</p> : null}
            {edges.map((e) => (
              <Disclosure key={e.id} title={t("features.map.between", { a: name(e.a), b: name(e.b) })} meta={t("features.map.pairs", { count: e.strength })}>
                <Directions links={e.links} a={e.a} b={e.b} name={name} {...names} />
              </Disclosure>
            ))}
          </>
        )}
        {(feature ? feature.links.length : group ? group.neighbors.length : edges.length) === 0
          ? <p className="py-3 text-sm text-fg-muted">{t("features.map.no_links")}</p> : null}
      </div>
    </section>
  );
}

/** 고른 기능의 연결: 이 기능에서 나가는 것, 이 기능으로 들어오는 것. 끝 목록에서 자신은 뺀다. */
function FeatureEvidence({ id, links, ...names }: Names & { id: string; links: MapLink[] }) {
  const t = useT();
  const out = links.filter((l) => l.from === id && toEnd(l) !== id);
  const inn = links.filter((l) => l.to === id && fromEnd(l) !== id);
  // 상자 숫자(이어진 곳, 방향 무관)와 아래 두 목록 수가 왜 다른지 한 줄로 밝힌다 — 양쪽으로 이어진 곳은 두 목록에 다 있다
  const outEnds = new Set(out.map((l) => toEnd(l)));
  const inEnds = new Set(inn.map((l) => fromEnd(l)));
  const both = [...outEnds].filter((e) => inEnds.has(e)).length;
  return (
    <div className="flex flex-col gap-4 pt-3">
      {outEnds.size + inEnds.size > 0 ? (
        <p className="text-sm text-fg-secondary">{t("features.map.totals", { total: outEnds.size + inEnds.size - both, out: outEnds.size, in: inEnds.size, both })}</p>
      ) : null}
      {([{ key: "out", these: out }, { key: "in", these: inn }] as const).map(({ key, these }) => these.length === 0 ? null : (
        <div key={key} className="flex flex-col gap-2">
          <h3 className="text-xs font-semibold text-fg-secondary">{t(`features.map.${key}`, { count: (key === "out" ? outEnds : inEnds).size })}</h3>
          <EvidenceList evidence={evidenceOf(these)} skip={id} {...names} />
        </div>
      ))}
    </div>
  );
}

/** 한 선의 근거를 방향마다(a → b, b → a). 같은 묶음 안이면 한 번. */
function Directions({ links, a, b, name, ...names }: Names & { links: MapLink[]; a: string; b: string; name: (g: string) => string }) {
  const t = useT();
  const ways = a === b ? [{ from: a, to: b }] : [{ from: a, to: b }, { from: b, to: a }];
  return (
    <div className="flex flex-col gap-3 pb-2">
      {ways.map((w) => {
        const these = links.filter((l) => l.fromGroup === w.from && l.toGroup === w.to);
        if (these.length === 0) { return null; }
        return (
          <div key={`${w.from}>${w.to}`} className="flex flex-col gap-2">
            {a !== b ? <h4 className="text-xs font-semibold text-fg-secondary">{t("features.map.direction", { from: name(w.from), to: name(w.to) })}</h4> : null}
            <EvidenceList evidence={evidenceOf(these)} {...names} />
          </div>
        );
      })}
    </div>
  );
}

const EVIDENCE_SHOWN = 5;

function EvidenceList({ evidence, skip, ...names }: Names & { evidence: Evidence[]; skip?: string }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const shown = all ? evidence : evidence.slice(0, EVIDENCE_SHOWN);
  return (
    <ul className="flex flex-col gap-2">
      {shown.map((ev) => (
        <li key={`${ev.kind}:${ev.via}`} className="flex min-w-0 flex-col gap-1 border-l-2 border-line py-1 pl-2 text-sm">
          <span className="flex min-w-0 items-baseline gap-2">
            <span aria-hidden="true" className={cn("h-2 w-2 shrink-0 self-center", KIND_DOT[ev.kind])} />
            <span className="shrink-0 text-xs text-fg-secondary">{t(`features.map.kind.${ev.kind}`)}</span>
            <span className="truncate font-medium text-fg" title={ev.via}>{ev.kind === "screen" ? ev.viaName || fileLabel(ev.via) : ev.via}</span>
          </span>
          <Ends role={t(`features.map.role.${ev.kind}_from`)} ends={ev.from.filter((e) => e !== skip)} {...names} />
          <Ends role={t(`features.map.role.${ev.kind}_to`)} ends={ev.to.filter((e) => e !== skip)} {...names} />
        </li>
      ))}
      {evidence.length > EVIDENCE_SHOWN && !all ? (
        <li>
          <button type="button" onClick={() => setAll(true)} className={cn("text-xs text-accent hover:underline", focusRing)}>
            {t("features.map.more", { count: evidence.length - EVIDENCE_SHOWN })}
          </button>
        </li>
      ) : null}
    </ul>
  );
}

const ENDS_SHOWN = 3;

/** 한쪽 끝들: 기능이면 기능 페이지 링크, 아니면(이벤트 핸들러) 파일 이름. */
function Ends({ role, ends, byFeature }: Names & { role: string; ends: string[] }) {
  const t = useT();
  if (ends.length === 0) { return null; }
  const head = ends.slice(0, ENDS_SHOWN);
  return (
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-xs text-fg-secondary">
      <span className="shrink-0 text-fg-muted">{role}</span>
      {head.map((id, i) => {
        const f = byFeature.get(id);
        return (
          <span key={id} className="min-w-0">
            {f ? (
              <AppLink to={featureHref(id)} className={cn("text-fg hover:text-accent hover:underline", focusRing)}>{f.name}</AppLink>
            ) : (
              <code className="text-fg" title={id}>{fileLabel(id)}</code>
            )}
            {i < head.length - 1 ? "," : null}
          </span>
        );
      })}
      {ends.length > ENDS_SHOWN ? <span className="text-fg-muted">{t("features.map.ends_more", { count: ends.length - ENDS_SHOWN })}</span> : null}
    </span>
  );
}
