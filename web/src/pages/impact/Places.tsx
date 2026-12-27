import { useState } from "react";
import { Button } from "@forgen-team/ui";
import type { ImpactNode } from "@/src/pages/code/impact/api";
import { useWidth } from "@/src/shared/lib/useWidth";
import { nodeName } from "@/src/pages/features/nodeNames";
import type { Feature } from "@/src/pages/features/api";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { AppLink } from "@/src/shared/lib/AppLink";
import { REPORT_CARD_INSET, ReportCard } from "@/src/shared/ui/ReportCard";
import type { AnswerSentence, Place, Places as PlaceList } from "./api";
import { CodePath, headOf } from "./answerLine";
import { ownersShort, SUBHEAD } from "./Problems";

/** 영향받는 곳의 묶음: 층(화면 · 서버 · 데이터), 바뀌는 코드가 없는 저장소는 따로. */
export type PlaceGroupId = "ui" | "srv" | "data" | "other";
const GROUPS: Array<{ id: PlaceGroupId; title: MessageKey }> = [
  { id: "ui", title: "impact.flow.layer.ui" },
  { id: "srv", title: "impact.flow.layer.srv" },
  { id: "data", title: "impact.flow.layer.data" },
  { id: "other", title: "impact.places.other" },
];

/** 묶음마다 처음 보이는 곳 수 — 나머지는 「n개 더」 [추정: 셸 1280 본문에서 묶음 넷이 한 화면 안팎]. */
export const PLACES_SHOWN = 5;

export const placeGroup = (p: Place): PlaceGroupId => (p.other ? "other" : p.layer);

/** 곳들을 묶음 순서(화면 → 서버 → 데이터 → 다른 저장소)로, 묶음 안은 서버가 준 순서(고칠 곳 → 문제 많은 곳 → 근거 많은 곳 → 분석 순). */
export function groupPlaces(list: Place[]): Array<{ id: PlaceGroupId; title: MessageKey; places: Place[] }> {
  return GROUPS.map((g) => ({ ...g, places: list.filter((p) => placeGroup(p) === g.id) })).filter((g) => g.places.length > 0);
}

/**
 * 곳의 업무 이름(이미 있는 데이터에서만 고른다, 새로 짓지 않음): 이름 붙은 화면 → 그 파일을 근거로 든 답의 영역 →
 * 요청이 닿은 API 의 기능·그 코드가 든 기능 → 없으면 null(파일 이름을 대신 보인다).
 */
export function placeName(features: Feature[], p: Place, api: (label: string) => string): string | null {
  const file = `${p.source}:${p.path}`;
  for (const f of features) {
    const j = (f.journeys ?? []).find((x) => x.named && x.file === file);
    if (j) { return j.name; }
  }
  const area = p.areas?.[0]?.trim();
  if (area) { return area; }
  const node: ImpactNode = { id: "", fileId: 0, source: p.source, path: p.path, depth: 0, score: 0,
    ...(p.symbol ? { symbol: p.symbol } : {}), ...(p.api ? { via: { from: "", kind: "http", certainty: "static", detail: p.api } } : {}) };
  return nodeName(features, node, api);
}

/**
 * 「n개 더」·「접기」(ghost 버튼) 글자를 목록 줄의 첫 글자(줄 왼쪽 테두리 2px + 안쪽 여백 0.25rem) 위치에 맞춘다 —
 * 공용 Button 의 안쪽 여백은 그대로 두고 이 화면에서만 바깥 틀을 왼쪽으로 당긴다.
 */
const MORE_ALIGN = "-ml-2";

export const fileOf = (path: string) => path.split("/").pop() || path;
/** 경로의 폴더(끝 「/」 포함, 폴더가 없으면 빈 문자열). */
export const dirOf = (path: string) => path.slice(0, path.lastIndexOf("/") + 1);
/** 파일 이름에서 확장자를 뺀 것(같은 이름 줄을 가르는 꼬리표). */
export const stemOf = (path: string) => fileOf(path).replace(/\.[^.]+$/, "") || fileOf(path);

/**
 * 묶음 안에서 업무 이름이 겹치는 곳(예: 「수금 결제 화면」이 여러 파일)은 그 줄들만 이름 뒤에 파일 이름(확장자 뺌)을 작게 붙여 가른다.
 * 겹치지 않는 이름·이름이 없어 파일 이름을 보이는 곳은 꼬리표가 없다. 접혀 있는 곳까지 묶음 전체로 센다.
 * 같은 이름 안에서 파일 이름까지 같으면(routes/v2/receipts.ts · services/v2/receipts.ts) 갈릴 때까지 위 폴더를 앞에 붙인다(「routes/v2/receipts」).
 */
export function nameTags(places: Place[], nameOf: (p: Place) => string | null): Map<Place, string> {
  const byName = new Map<string, Place[]>();
  for (const p of places) {
    const n = nameOf(p);
    if (n) { byName.set(n, [...(byName.get(n) ?? []), p]); }
  }
  const out = new Map<Place, string>();
  for (const same of byName.values()) {
    if (same.length < 2) { continue; }
    const tagOf = (p: Place, depth: number) => {
      const dirs = p.path.split("/").slice(0, -1);
      return [...dirs.slice(Math.max(0, dirs.length - depth)), stemOf(p.path)].join("/");
    };
    for (const p of same) {
      let depth = 0;
      const max = p.path.split("/").length - 1;
      while (depth < max && same.some((q) => q !== p && tagOf(q, depth) === tagOf(p, depth))) { depth++; }
      out.set(p, tagOf(p, depth));
    }
  }
  return out;
}

const REM = 16;
/** 칸 배치에서 이름 칸을 뺀 폭: 구분 3.5 + 문제 5.5(영어 「2 problems」가 한 줄) + 테스트 5 + 근거 3.5 + 담당자 8 rem, 칸 사이 0.75rem×5, 좌우 안쪽 여백 0.25rem×2, 왼쪽 테두리 2px. */
const PLACE_REST = (3.5 + 5.5 + 5 + 3.5 + 8 + 3.75 + 0.5) * REM + 2;
/** 이름 칸이 지켜야 할 폭(16rem) — 코드 경로가 그 아래에 들어가므로 문제 목록 요약 칸(12rem)보다 넓게. 안 남으면 이름 아래 한 줄에 나머지. */
export const PLACE_NAME_MIN = 16 * REM;

/** 칸이 실제로 쓰는 폭(창 폭이 아님 — Witems 셸 안은 왼쪽 메뉴만큼 좁다)으로 행 배치를 고른다. width 는 칸 바깥 폭, 목록은 그 안쪽. */
export function placesLayout(width: number): "narrow" | "wide" {
  return width - REPORT_CARD_INSET - PLACE_REST >= PLACE_NAME_MIN ? "wide" : "narrow";
}

function PlaceRow({ p, name, tag, row, lit, mine, items }: { p: Place; name: string | null; tag?: string; row: "narrow" | "wide"; lit: boolean; mine: boolean; items: AnswerSentence[] }) {
  const t = useT();
  const cols = row === "wide";
  const names = p.owners.map((o) => o.displayName);
  const problems = (p.problems ?? []).map((i) => items[i]).filter((x): x is AnswerSentence => Boolean(x));
  const owners = ownersShort(names, (count) => t("impact.problems.more", { count }));
  const tested = p.tested === "yes" ? t("impact.places.tested") : p.tested === "no" ? t("impact.places.untested") : "";
  return (
    // 표시 줄(왼쪽 테두리)은 안쪽 틀에 — li 테두리 색은 목록 구분선 색이 덮는다
    <li data-place={`${p.source}:${p.path}`} data-lit={lit ? "" : undefined} data-mine={mine ? "" : undefined} className="flex min-w-0">
      <div className={cn("grid w-full min-w-0 items-baseline gap-x-3 border-l-2 px-1 py-2 text-sm",
        cols ? "grid-cols-[3.5rem_minmax(0,1fr)_5.5rem_5rem_3.5rem_minmax(0,8rem)]" : "grid-cols-[3.5rem_minmax(0,1fr)]",
        mine ? "border-accent" : "border-transparent", lit && "bg-accent-subtle")}>
      <span className={cn("whitespace-nowrap", p.fix ? "font-semibold text-fg" : "text-fg-secondary")}>{t(p.fix ? "impact.places.fix" : "impact.places.check")}</span>
      <span className="flex min-w-0 flex-col">
        {/* 업무 이름이 없어 파일 이름으로 대신한 줄은 업무 이름보다 가볍게(고정폭·작게·보조색) — 아래 경로 줄은 겹치는 파일 이름을 빼고 폴더만 */}
        <span data-fallback={name ? undefined : ""} className={cn("break-words", name ? "text-fg" : "font-mono text-xs text-fg-secondary")}>{name ?? fileOf(p.path)}{/* 좁은 배치는 이름 아래 줄 — 이름 옆에 붙이면 이름이 꺾이고 긴 파일 이름이 낱말 중간에서 잘린다 */}
          {tag ? <span data-tag="" className={cn("text-xs text-fg-muted", cols ? "ml-1" : "block")}>{tag}</span> : null}</span>
        <span className="min-w-0 text-xs text-fg-muted">
          {p.reached ? null : <span className="mr-2 whitespace-nowrap">{t("impact.places.unreached")}</span>}
          {/* 다른 저장소의 곳은 저장소 이름부터 */}
          {name || dirOf(p.path) || p.other ? <CodePath path={`${p.other ? `${p.source}/` : ""}${name ? p.path : dirOf(p.path)}`} /> : null}
        </span>
      </span>
      {/* 좁은 배치: 이름 아래 한 줄(담당자 → 문제 → 테스트 → 근거, 꺾여도 잘리지 않음) / 칸 배치: 칸으로 펼침(빈 칸도 자리를 지킨다) */}
      <span className={cn("min-w-0 text-fg-secondary", cols ? "contents" : "col-start-2 flex flex-wrap gap-x-3 text-xs empty:hidden")}>
        {!cols && names.length > 0 ? <span title={names.join(", ")} className="whitespace-nowrap text-fg">{owners}</span> : null}
        {problems.length > 0 || cols ? (
          <span className={cn("whitespace-nowrap", problems.length > 0 && "font-semibold text-fg")} title={problems.map((x) => headOf(x)).join("\n") || undefined}>
            {problems.length > 0 ? t("impact.places.problems", { count: problems.length }) : null}
          </span>
        ) : null}
        {tested || cols ? <span className={cn("whitespace-nowrap", p.tested === "no" && "text-fg")}>{tested}</span> : null}
        {p.refs > 0 || cols ? <span className="whitespace-nowrap text-xs text-fg-muted">{p.refs > 0 ? t("impact.answer.refs", { count: p.refs }) : null}</span> : null}
        {cols ? <span title={names.join(", ") || undefined} className="min-w-0 break-words">{owners}</span> : null}
      </span>
      </div>
    </li>
  );
}

/**
 * 영향받는 곳 전체 목록(2026-12-11 오너: "문제가 생길 수 있으면 그건 전부 확인하는게 맞아"): 분석이 닿은 파일 전부와 답이 근거로 든 파일을
 * 층별로 한 목록에. 곳마다 고칠 곳/확인만 · 업무 이름(코드 경로는 작게, 자르지 않음) · 걸린 문제 수 · 테스트 있음/없음 · 근거 수 · 담당자.
 * 묶음마다 처음 몇 개 + 「n개 더」. 고른 문제(lit)가 걸린 곳은 강조색 바탕, 고른 사람(who)의 곳은 강조색 왼쪽 줄 — 둘 다 접혀 있어도 보인다.
 */
export function PlacesList({ places, items, nameOf, lit, who, fullHref }: {
  places: PlaceList; items: AnswerSentence[]; nameOf: (p: Place) => string | null; lit: number | null; who: string | null;
  /** 접어 둔 곳이 있는 전체 결과 화면 — 있으면 안내 문장의 「전체 결과」가 링크 */
  fullHref?: string;
}) {
  const t = useT();
  const [measure, width] = useWidth();
  const [open, setOpen] = useState<Set<PlaceGroupId>>(new Set());
  const groups = groupPlaces(places.list);
  const said = places.said ?? [];
  if (groups.length === 0 && said.length === 0) { return null; }
  const row = placesLayout(width);
  const title = t("impact.places.title");
  return (
    <div ref={measure} data-row={row} className="flex min-w-0 flex-col gap-3">
    {groups.length > 0 ? <ReportCard title={title} count={places.list.length}>
      {groups.map((g) => {
        const all = open.has(g.id);
        const marked = (p: Place) => (lit !== null && (p.problems ?? []).includes(lit)) || (who !== null && p.owners.some((o) => o.identityId === who));
        const shown = all ? g.places : g.places.filter((p, k) => k < PLACES_SHOWN || marked(p));
        const rest = g.places.length - shown.length;
        const name = t(g.title);
        const tags = nameTags(g.places, nameOf);
        return (
          <section key={g.id} aria-label={name} className="flex min-w-0 flex-col">
            <h4 className={SUBHEAD}>
              {name} <span className="font-normal text-fg-muted">{g.places.length}</span>
            </h4>
            <ol aria-label={name} className="flex min-w-0 flex-col divide-y divide-line-subtle">
              {shown.map((p) => (
                <PlaceRow key={`${p.source}:${p.path}`} p={p} name={nameOf(p)} tag={tags.get(p)} row={row} items={items}
                  lit={lit !== null && (p.problems ?? []).includes(lit)} mine={who !== null && p.owners.some((o) => o.identityId === who)} />
              ))}
            </ol>
            {rest > 0 || (all && g.places.length > PLACES_SHOWN) ? (
              <div className={MORE_ALIGN}>
                <Button type="button" size="sm" variant="ghost" aria-expanded={all}
                  onClick={() => setOpen((s) => { const n = new Set(s); if (n.has(g.id)) { n.delete(g.id); } else { n.add(g.id); } return n; })}>
                  {all ? t("impact.places.less") : t("impact.places.more", { count: rest })}
                </Button>
              </div>
            ) : null}
          </section>
        );
      })}
      {places.folded > 0 ? <Folded count={places.folded} href={fullHref} /> : null}
    </ReportCard> : null}
    {said.length > 0 ? <SaidFiles files={said} nameOf={nameOf} /> : null}
    </div>
  );
}

/**
 * 말이 같은 파일: 질문의 말이 들어 있지만 영향받는 곳 목록에 없는 파일. 닿는다고 확인된 곳이 아니라서 다른 칸에 두고
 * 고칠 곳/확인만·문제·테스트·담당자를 붙이지 않는다. 처음 몇 개 + 「n개 더」는 영향받는 곳과 같다.
 */
function SaidFiles({ files, nameOf }: { files: NonNullable<PlaceList["said"]>; nameOf: (p: Place) => string | null }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const title = t("impact.places.said");
  const list = files.map((f): Place => ({ ...f, layer: "srv", refs: 0, owners: [] }));
  const tags = nameTags(list, nameOf);
  const rest = list.length - PLACES_SHOWN;
  return (
    <ReportCard title={title} count={list.length}>
      <ol aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
        {(all ? list : list.slice(0, PLACES_SHOWN)).map((p) => {
          const name = nameOf(p);
          const tag = tags.get(p);
          return (
            <li key={`${p.source}:${p.path}`} data-said={`${p.source}:${p.path}`} className="flex min-w-0 flex-col px-1 py-2 text-sm">
              <span className={cn("break-words", name ? "text-fg" : "font-mono text-xs text-fg-secondary")}>{name ?? fileOf(p.path)}
                {tag ? <span className="ml-1 text-xs text-fg-muted">{tag}</span> : null}</span>
              <CodePath path={`${p.source}/${name ? p.path : dirOf(p.path)}`} />
            </li>
          );
        })}
      </ol>
      {rest > 0 ? (
        <div className={MORE_ALIGN}>
          <Button type="button" size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
            {all ? t("impact.places.less") : t("impact.places.more", { count: rest })}
          </Button>
        </div>
      ) : null}
    </ReportCard>
  );
}

/** 「약하게 닿아 접어 둔 곳 n곳은 전체 결과에 있어요」 — 「전체 결과」는 전체 결과 화면 링크(주소가 있을 때). */
function Folded({ count, href }: { count: number; href?: string }) {
  const t = useT();
  const [before, after = ""] = t("impact.places.folded", { count }).split("{link}");
  const label = t("impact.places.folded_link");
  return (
    <p data-folded="" className="text-xs text-fg-muted">
      {before}
      {href ? <AppLink to={href} className={cn("text-accent-text underline underline-offset-2", focusRing)}>{label}</AppLink> : label}
      {after}
    </p>
  );
}
