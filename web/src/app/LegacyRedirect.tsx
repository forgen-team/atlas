import { Navigate, useLocation } from "react-router-dom";
import { ListSkeleton } from "@forgen-team/ui";
import { featureHref, featureOfTarget, useFeatures, type Feature } from "@/src/pages/features/api";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";

/** 옛 주소가 가리키던 것: 고정 주소, 또는 기능 목록에서 찾아야 하는 코드 대상·카드. */
export type LegacyPlace = { href: string } | { target: string; run: string | null } | { card: string };

const decode = (s: string) => {
  try { return decodeURIComponent(s); } catch { return s; }
};

/**
 * 옛 주소 → 갈 곳(시안 v2: 지도·지식·오늘 화면을 없앴다). 북마크·⌘K 기록·옛 셸 링크를 받는다.
 * 코드 대상(`/map/:kind/:id`·`/code/:kind/:id`·`/flow?route=|file=`)은 그 대상이 든 기능 페이지(분석 `?run=` 은 그 페이지에서 보인다),
 * 카드(`/knowledge?card=`·`/cards?card=`)는 그 카드가 든 기능 페이지, 나머지(지도·지식·오늘 처음 화면, 업무 영역 등)는 기능 목록.
 * `/sources` → 설정 › 수집, `/settings/eval` → 운영 › 평가.
 */
export function legacyPlace(pathname: string, search: string): LegacyPlace {
  const q = new URLSearchParams(search);
  const run = q.get("run");
  const target = /^\/(?:map|code)\/([^/]+)\/(.+)$/.exec(pathname);
  if (target) {
    const kind = target[1] ?? "";
    const id = decode(target[2] ?? "");
    if (kind === "file" || kind === "route") { return { target: id, run }; }
    if (kind === "entry") { return { target: id.slice(id.indexOf(":") + 1), run }; }
    return { href: "/" };
  }
  if (pathname === "/flow") {
    const start = q.get("route") ?? q.get("file");
    return start ? { target: start, run: null } : { href: "/" };
  }
  const card = q.get("card");
  if ((pathname === "/knowledge" || pathname === "/cards") && card) { return { card }; }
  // 묻기 화면은 기능·묻기 한 화면의 답 칸으로
  const thread = /^\/ask\/([^/]+)$/.exec(pathname);
  if (thread) { return { href: `/answers/${thread[1]}` }; }
  if (pathname === "/ask") {
    const question = q.get("q")?.trim();
    return { href: question ? `/answers?q=${encodeURIComponent(question)}` : "/" };
  }
  if (pathname === "/sources") { return { href: q.get("new") ? "/settings/collect?new=1" : "/settings/collect" }; }
  if (__WITEMS__ && pathname === "/settings/eval") { return { href: search ? `/ops/eval${search}` : "/ops/eval" }; }
  return { href: "/" };
}

/** 찾은 기능의 페이지, 못 찾으면 기능 목록. */
export function legacyTarget(place: LegacyPlace, features: Feature[]): string {
  if ("href" in place) { return place.href; }
  if ("card" in place) {
    const f = features.find((x) => (x.cards ?? []).includes(place.card));
    return f ? featureHref(f.id) : "/";
  }
  const f = featureOfTarget(features, place.target);
  return f ? featureHref(f.id, place.run) : "/";
}

/** 옛 주소를 새 주소로 replace — 기능을 찾아야 하면 기능 목록을 읽는 동안 뼈대를 보인다. */
export function LegacyRedirect() {
  const { pathname, search } = useLocation();
  const place = legacyPlace(pathname, search);
  const lookup = !("href" in place);
  const { workspace, isLoading } = useCurrentWorkspace();
  const list = useFeatures(lookup ? (workspace?.id ?? null) : null);
  if (lookup && (isLoading || list.isLoading)) { return <ListSkeleton rows={4} />; }
  return <Navigate to={legacyTarget(place, list.data?.features ?? [])} replace />;
}
