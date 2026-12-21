import { useState } from "react";
import { InlineText } from "@/src/pages/ask/TurnView";
import { useWidth } from "@/src/shared/lib/useWidth";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { REPORT_CARD_INSET, ReportCard } from "@/src/shared/ui/ReportCard";
import { cn, focusRing } from "@/src/shared/lib/cn";
import type { AnswerSentence, AskAnswer, Flow, Owner, OwnerAreas, Owners } from "./api";
import { Detail, Grade, LAYER_NAME, headOf, type Line } from "./answerLine";

export interface ProblemRow { line: Line; owners: Owner[] }

/** 묶음 순서: 정할 것 → 확인된 위험 → 추정 위험. */
const group = (x: AnswerSentence) => (x.section === "decide" ? 0 : x.grade === "code" ? 1 : 2);
/** 묶음 소제목 — group() 순서. */
const PROBLEM_GROUPS: Array<{ key: string; title: MessageKey }> = [
  { key: "decide", title: "impact.problems.group.decide" },
  { key: "confirmed", title: "impact.problems.group.confirmed" },
  { key: "inferred", title: "impact.problems.group.inferred" },
];
/** 칸 안 소제목: 칸 제목(text-sm font-semibold text-fg)보다 한 단계 낮게(2026-12-11 감사 F-03). Places 의 층 소제목과 같은 모양. */
export const SUBHEAD = "flex min-w-0 items-baseline gap-2 border-b border-line-subtle py-1 text-xs font-semibold text-fg-secondary";

/**
 * 답의 정할 것·위험을 하나도 빼지 않고 한 줄씩(2026-12-11 오너: "문제가 생길 수 있으면 그건 전부 확인하는게 맞아").
 * 정할 것 → 확인된 위험 → 추정 위험, 같은 묶음 안에서는 근거가 많은 순(같으면 답의 순서). 담당자는 그 줄이 가리키는 코드의 담당자.
 */
export function problemRows(items: AnswerSentence[], owners?: Owners): ProblemRow[] {
  return items
    .map((x, i) => ({ line: { i, x }, owners: owners?.byItem?.[i] ?? [] }))
    .filter((r) => r.line.x.section === "decide" || r.line.x.section === "risk")
    .sort((p, q) => group(p.line.x) - group(q.line.x) || q.line.x.refs.length - p.line.x.refs.length || p.line.i - q.line.i);
}

/** 영역 이름 → 그 카드가 흐름 그림에서 걸린 칸 이름. */
export type PlaceOf = (area: string) => string;

/**
 * 영역 카드가 실제로 걸린 칸(흐름 그림과 같은 낱말): 정거장(화면·서버·데이터)이면 그 층, 정거장이 있는데 걸리지 않았으면
 * "호출로 안 닿는 곳 · 서버"처럼 그 열 카드의 층 칩과 같은 층을 함께, 정거장이 없는 답(실행이 지워짐)이면 ""
 * (layoutFlow 와 같은 판정 — 카드는 area.station 의 정거장에 걸린다).
 */
export function placeFn(flow: Flow | undefined, layerName: (l: "ui" | "srv" | "data") => string, unreached: string): PlaceOf {
  const stations = new Set((flow?.stations ?? []).map((s) => s.layer));
  const areas = new Map((flow?.areas ?? []).map((a) => [a.name, a] as const));
  return (area) => {
    if (stations.size === 0) { return ""; }
    const a = area ? areas.get(area) : undefined;
    if (a?.station && stations.has(a.station)) { return layerName(a.station); }
    return a ? `${unreached} · ${layerName(a.layer)}` : unreached;
  };
}

const REM = 16;
/** 요약 칸이 늘 지켜야 할 폭(약 12rem) — 이만큼 안 남으면 좁은 배치(요약 한 줄 + 보조 줄)로. */
export const SUMMARY_MIN = 12 * REM;
/**
 * 칸 배치에서 요약을 뺀 나머지 폭: 어디 + 등급·근거 6.5 + 담당자 rem, 칸 사이 0.75rem×3, 좌우 안쪽 여백 0.25rem×2, 왼쪽 테두리 2px.
 * 종류 칸(3.5rem + 칸 사이)은 묶음 소제목이 말하므로 빼고 그 폭을 「어디」에 넘겼다(9 → 13.25, 12 → 16.25 — 2026-12-11 리드).
 */
const ROW_REST = { wide: (13.25 + 6.5 + 8 + 2.25 + 0.5) * REM + 2, wider: (16.25 + 6.5 + 10 + 2.25 + 0.5) * REM + 2 } as const;
export type RowLayout = "narrow" | "wide" | "wider";

/** 목록이 실제로 쓰는 폭으로 행 배치를 고른다: 요약이 SUMMARY_MIN 이상 남는 가장 넓은 칸 배치, 없으면 좁은 배치. */
export function rowLayout(listWidth: number): RowLayout {
  if (listWidth - ROW_REST.wider >= SUMMARY_MIN) { return "wider"; }
  if (listWidth - ROW_REST.wide >= SUMMARY_MIN) { return "wide"; }
  return "narrow";
}

/**
 * 화면 폭이 아니라 이 묶음 자신의 폭(Witems 셸 안이면 왼쪽 메뉴를 뺀 폭)으로 배치를 고른다. width 는 칸 바깥 폭 —
 * 목록 폭은 칸 테두리·안쪽 여백을 뺀 폭. 「얘기할 사람」 칸은 옆에 두지 않고 늘 문제 칸 아래 전체 폭(2026-12-11 감사 F-04).
 */
export function problemsLayout(width: number): RowLayout {
  return rowLayout(width - REPORT_CARD_INSET);
}

/** 담당자 칸: 첫 사람 이름 + "외 n"(글자 중간에서 자르지 않는다). */
export function ownersShort(names: string[], more: (count: number) => string): string {
  if (names.length === 0) { return ""; }
  return names.length > 1 ? `${names[0]} ${more(names.length - 1)}` : names[0]!;
}

/** 사람이 맡은 영역을 걸린 칸별로(칸과 영역 사이는 목록과 같은 " · "): "서버 · 선수금 잔액, 수금 기록 / 화면 · 수금 목록". 칸을 모르는 영역은 이름만. */
export function areasByPlace(areas: string[], placeOf: PlaceOf): string {
  const groups: Array<{ place: string; names: string[] }> = [];
  for (const a of areas) {
    const place = placeOf(a);
    const g = groups.find((x) => x.place === place);
    if (g) { g.names.push(a); } else { groups.push({ place, names: [a] }); }
  }
  return groups.map((g) => (g.place ? `${g.place} · ${g.names.join(", ")}` : g.names.join(", "))).join(" / ");
}

function People({ people, aiLines, placeOf, who, onWho, narrow }: { people: OwnerAreas[]; aiLines: AnswerSentence[]; placeOf: PlaceOf; who: string | null; onWho: (id: string | null) => void; narrow: boolean }) {
  const t = useT();
  const title = t("impact.problems.people");
  if (people.length === 0 && aiLines.length === 0) { return null; }
  return (
    <ReportCard title={title}>
      {people.length > 0 ? (
        <ul aria-label={title} className="flex min-w-0 flex-col text-sm">
          {people.map((p) => {
            const on = who === p.identityId;
            const areas = areasByPlace(p.areas, placeOf);
            return (
              <li key={p.identityId} className="flex min-w-0">
                {/* 이름 | 맡은 영역 | 문제 n건(오른쪽 끝) — 건수는 영역 이름 흐름과 섞지 않는다. 좁으면 건수는 이름 아래.
                    누르면 그 사람의 문제 줄 표시(다시 누르면 풂) */}
                <button type="button" aria-pressed={on} onClick={() => onWho(on ? null : p.identityId)} disabled={p.items === 0}
                  className={cn("grid min-h-touch w-full min-w-0 items-baseline gap-x-3 px-1 py-1 text-left",
                    narrow ? "grid-cols-[6rem_minmax(0,1fr)]" : "grid-cols-[8rem_minmax(0,1fr)_auto]",
                    on ? "bg-accent-subtle" : "enabled:hover:bg-canvas-hover", focusRing)}>
                  <span className="min-w-0 break-words font-semibold text-fg">{p.displayName}</span>
                  <span data-areas="" className={cn("min-w-0 break-words text-fg-secondary", narrow && "row-span-2")}>{areas}</span>
                  <span data-count="" className={cn("whitespace-nowrap text-fg", narrow ? "col-start-1 row-start-2 text-xs" : "text-right")}>
                    {p.items > 0 ? t("impact.problems.count", { count: p.items }) : null}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      ) : (
        // 실행이 지워진 옛 답: 담당자 계산이 없으니 AI 가 쓴 사람 문장을 그대로
        aiLines.map((x, k) => <p key={k} className="break-words text-sm text-fg-secondary"><InlineText text={x.text} /></p>)
      )}
    </ReportCard>
  );
}

/**
 * 「확인할 문제」 목록과 「얘기할 사람」: 짧은 답 아래, 영향받는 곳 목록 위. 줄을 누르면(onPick) 고른 줄이 되어 그 아래에 원문·근거를 펴고
 * (answer 가 있을 때) 영향받는 곳 목록이 그 문제가 걸린 곳을 강조한다 — 다시 누르면 풂.
 * 사람을 누르면 그 사람이 맡은 문제 줄에 표시를 하고 나머지는 흐리게(다시 누르면 풂). who·onWho 를 주면 밖에서 같은 사람을 쓴다(영향받는 곳 목록).
 * 한 줄짜리 촘촘한 행 — 목록 폭에 요약 12rem 이 남으면 요약 · 어디 · 근거(정할 것은 등급도) · 담당자 칸, 아니면 요약 아래 한 줄(problemsLayout).
 * 「어디」는 자르지 않고 칸 안에서 줄을 바꾼다(2026-12-11: "호출로 안 닿는 곳 · 서버 · 수금 …"이 잘려 어디인지 안 보였다).
 */
export function Problems({ items, flow, owners, lit, onPick, answer, who: whoProp, onWho }: {
  items: AnswerSentence[]; flow?: Flow; owners?: Owners; lit: number | null; onPick: (line: Line) => void;
  answer?: AskAnswer; who?: string | null; onWho?: (id: string | null) => void;
}) {
  const t = useT();
  const [ownWho, setOwnWho] = useState<string | null>(null);
  const who = whoProp === undefined ? ownWho : whoProp;
  const setWho = (id: string | null) => { setOwnWho(id); onWho?.(id); };
  const [measure, width] = useWidth();
  const rows = problemRows(items, owners);
  const placeOf = placeFn(flow, (l) => t(LAYER_NAME[l]), t("impact.flow.unreached"));
  const aiLines = items.filter((x) => x.section === "people");
  const people = owners?.people ?? [];
  if (rows.length === 0 && people.length === 0 && aiLines.length === 0) { return null; }
  const title = t("impact.problems.title");
  // 폭을 재기 전(첫 그리기)·잴 수 없는 환경은 width 가 무한대 → 가장 넓은 배치
  const row = problemsLayout(width);
  const cols = row !== "narrow";
  // 정할 것 → 확인된 위험 → 추정 위험 묶음마다 작은 소제목(빈 묶음은 그리지 않음)
  const parts = PROBLEM_GROUPS.map((g, k) => ({ ...g, rows: rows.filter((r) => group(r.line.x) === k) })).filter((g) => g.rows.length > 0);
  return (
    <div ref={measure} data-row={row} className="flex min-w-0 flex-col gap-3">
      {rows.length > 0 ? (
        <ReportCard title={title} count={rows.length}>
          {parts.map((part) => (
          <div key={part.key} data-group={part.key} className="flex min-w-0 flex-col">
          <h4 className={SUBHEAD}>{t(part.title)} <span className="font-normal text-fg-muted">{part.rows.length}</span></h4>
          <ol aria-label={t(part.title)} className="flex min-w-0 flex-col divide-y divide-line-subtle">
            {part.rows.map(({ line, owners: whose }) => {
              const x = line.x;
              const area = x.area?.trim() ?? "";
              const where = [placeOf(area), area || t("impact.map.other")].filter(Boolean).join(" · ");
              const mine = who !== null && whose.some((p) => p.identityId === who);
              const names = whose.map((p) => p.displayName);
              const full = x.text.replace(/`/g, "");
              return (
                // 강조 줄은 버튼 왼쪽 테두리(li 테두리 색은 목록의 구분선 색이 덮는다)
                <li key={line.i} data-mine={mine ? "" : undefined} className={cn("flex min-w-0 flex-col", who !== null && !mine && "opacity-50")}>
                  <button type="button" onClick={() => onPick(line)} aria-current={lit === line.i ? "true" : undefined} aria-expanded={answer ? lit === line.i : undefined} title={names.length > 0 ? `${full}\n${names.join(", ")}` : full}
                    className={cn("grid min-h-touch w-full min-w-0 items-baseline gap-x-3 border-l-2 px-1 py-1 text-left text-sm",
                      row === "narrow" && "grid-cols-[minmax(0,1fr)]",
                      row === "wide" && "grid-cols-[minmax(0,1fr)_minmax(0,13.25rem)_6.5rem_minmax(0,8rem)]",
                      row === "wider" && "grid-cols-[minmax(0,1fr)_minmax(0,16.25rem)_6.5rem_minmax(0,10rem)]",
                      mine ? "border-accent" : "border-transparent",
                      lit === line.i ? "bg-accent-subtle" : "hover:bg-canvas-hover", focusRing)}>
                    {/* 종류(정할 것·위험)는 묶음 소제목이 말한다 — 줄에는 두지 않는다 */}
                    <span data-summary="" className="truncate text-fg">{headOf(x)}</span>
                    {/* 좁은 배치: 요약 아래 한 줄 = 담당자 | 어디(남는 폭, 그 안에서 줄 바꿈 — 자르지 않음) | 근거(줄 끝 칸, 자리가 있으면 늘 같은 줄)
                        칸 배치: 칸으로 펼침(담당자는 맨 끝 칸, 넘치면 말줄임 — 전원은 title) */}
                    <span className={cn("min-w-0 text-fg-secondary", cols ? "contents" : "grid grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-3 text-xs")}>
                      {names.length > 0 ? (
                        <span title={names.join(", ")} className={cols ? "order-last min-w-0 truncate" : "shrink-0 whitespace-nowrap text-fg"}>
                          {ownersShort(names, (count) => t("impact.problems.more", { count }))}
                        </span>
                      ) : <span aria-hidden="true" className={cols ? "order-last" : undefined} />}
                      <span data-where="" className="min-w-0 break-words">{where}</span>
                      {/* 확인/추정은 위험 묶음 소제목(확인된 위험·추정 위험)이 말한다 — 정할 것 묶음에서만 줄에 둔다 */}
                      <span data-grade="" className="shrink-0 whitespace-nowrap text-xs text-fg-muted">{part.key === "decide" ? <><Grade grade={x.grade} /> · </> : null}{t("impact.answer.refs", { count: x.refs.length })}</span>
                    </span>
                    {/* 접힌 줄에서도 「어떤 때 무엇이 어떻게 달라지는지」를 읽는다 — 펼치면 같은 문장이 아래에 나오므로 뺀다 */}
                    {x.headline?.trim() && !(answer && lit === line.i) ? (
                      <span data-text="" className="order-last col-span-full min-w-0 break-words text-xs leading-5 text-fg-secondary [&_code]:break-keep"><InlineText text={x.text} /></span>
                    ) : null}
                  </button>
                  {answer && lit === line.i ? <div className="min-w-0 pb-2 pl-1"><Detail x={x} answer={answer} /></div> : null}
                </li>
              );
            })}
          </ol>
          </div>
          ))}
        </ReportCard>
      ) : null}
      <People people={people} aiLines={aiLines} placeOf={placeOf} who={who} onWho={setWho} narrow={!cols} />
    </div>
  );
}
