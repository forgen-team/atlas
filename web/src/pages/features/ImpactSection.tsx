import { useEffect, useRef, useState, type ReactNode } from "react";
import { Button } from "@forgen-team/ui";
import { useStartImpact } from "@/src/pages/code/impact/api";
import { ResultView } from "@/src/pages/code/impact/ResultView";
import { describeError } from "@/src/shared/api/client";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { commitsIn } from "@/src/shared/lib/people";
import type { DataUse, FeatureDetail, ImpactLink, ImpactScreen } from "./api";
import { fileName, journeyName, useResultNames } from "./nodeNames";
import { useShownRunContext, type ShownRun } from "./shownRun";

const PLACE_APIS = 4;
const PLACE_SCREENS = 3;
/** 한 줄에 보이는 칸 수 — 나머지는 '외 N칸' */
const SHOWN_COLS = 2;
/** 데이터 한 줄에서 첫 표 뒤에 이름을 보이는 표 수 */
const SHOWN_TABLES = 3;
/** 줄 앞 종류 칸(화면·기능·API): 낱말 중간에서 끊기지 않게 한 줄로, 줄마다 같은 폭(길면 늘어난다). */
const KIND_CELL = "min-w-14 shrink-0 whitespace-nowrap text-xs text-fg-muted";

type T = ReturnType<typeof useT>;

/** 표.칸(칸이 많으면 앞 두 개와 '외 N칸', 칸을 모르면 표 이름만). */
function cols(t: T, table: string, list: string[] | null | undefined): string {
  const c = list ?? [];
  if (c.length === 0) { return table; }
  const shown = `${table}.${c.slice(0, SHOWN_COLS).join("·")}`;
  return c.length > SHOWN_COLS ? t("features.impact.more_cols", { cols: shown, count: c.length - SHOWN_COLS }) : shown;
}

/** 데이터 한 줄: 쓰는 표·칸 먼저, 읽기만 하면 '다른 기능 데이터는 안 바뀜'. */
function dataLine(t: T, data: DataUse[]): string {
  const written = data.filter((d) => d.write);
  const read = data.filter((d) => !d.write);
  // 첫 표만 칸까지, 나머지는 표 이름만(많으면 '외 표 N개')
  const names = (list: DataUse[], pick: (d: DataUse) => string[] | null) => {
    const [first, ...rest] = list;
    if (!first) { return ""; }
    const head = cols(t, first.table, pick(first));
    if (rest.length === 0) { return head; }
    const tail = rest.slice(0, SHOWN_TABLES).map((d) => d.table).join("·");
    const more = rest.length > SHOWN_TABLES ? t("features.impact.more_tables", { tables: tail, count: rest.length - SHOWN_TABLES }) : tail;
    return `${head} · ${more}`;
  };
  if (written.length === 0) { return t("features.impact.data.read_only", { data: names(read, (d) => d.reads) }); }
  const w = t("features.impact.data.writes", { data: names(written, (d) => d.writes) });
  return read.length === 0 ? w : `${w} · ${t("features.impact.data.reads", { count: read.length })}`;
}

/** 이 기능이 쓰는 표 중 화면 경로 끝에 놓을 것(쓰는 것 먼저). */
function mainData(t: T, data: DataUse[]): string {
  const d = data.find((x) => x.write) ?? data[0];
  if (!d) { return ""; }
  return cols(t, d.table, d.write ? d.writes : d.reads);
}

/** 코드 이름: 파일 › 함수(함수를 모르면 파일만) — 펼친 경로에만 보인다. */
const codeName = (file: string, code?: string) => (code ? `${fileName(file)} › ${code}` : fileName(file));

/** 화면 이름: 업무 이름이 있으면 그것, 없으면 파일 이름을 작게(코드 이름은 펼친 경로에만). */
export function PlaceName({ name, file, className }: { name: string; file: string; className?: string }) {
  return name
    ? <span className={cn("min-w-0 truncate text-sm font-semibold text-fg", className)}>{name}</span>
    : <span className={cn("min-w-0 truncate text-xs text-fg-muted", className)}>{fileName(file)}</span>;
}

/** 펼치면 보이는 경로: 화면 → API → 표.칸. */
function Path({ parts }: { parts: string[] }) {
  return (
    <ol className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg">
      {parts.filter(Boolean).map((p, i) => (
        <li key={i} className="flex min-w-0 items-center gap-2">
          {i > 0 ? <span aria-hidden="true" className="text-fg-muted">→</span> : null}
          <span className="min-w-0 break-all border border-line bg-canvas px-2 py-0.5">{p}</span>
        </li>
      ))}
    </ol>
  );
}

/** 영향 한 줄: 누르면 그 자리에서 경로가 펼쳐진다(페이지 이동 없음). */
function Row({ kind, name, why, children }: { kind: string; name: ReactNode; why: string; children: ReactNode }) {
  return (
    <li>
      <details className="group border-b border-line-subtle last:border-b-0">
        <summary className={cn("flex min-h-touch min-w-0 cursor-pointer items-center gap-3 px-3 py-1.5 hover:bg-canvas-hover", focusRing)}>
          <span className={KIND_CELL}>{kind}</span>
          {typeof name === "string" ? <span className="min-w-0 truncate text-sm font-semibold text-fg">{name}</span> : name}
          <span className="min-w-0 flex-1 truncate text-xs text-fg-secondary">{why}</span>
          <span aria-hidden="true" className="shrink-0 text-xs text-fg-muted group-open:rotate-90">▸</span>
        </summary>
        <div className="flex flex-col gap-2 px-3 pb-3 pl-20">{children}</div>
      </details>
    </li>
  );
}

function linkWhy(t: T, l: ImpactLink): string {
  const what = cols(t, l.table, l.columns);
  return l.op === "write" ? t("features.impact.op.write", { what }) : t("features.impact.op.read", { what });
}

function FeatureLinkRow({ l }: { l: ImpactLink }) {
  const t = useT();
  return (
    <Row kind={t("features.impact.feature")} name={l.name} why={linkWhy(t, l)}>
      <Path parts={[l.screen ?? "", l.api, cols(t, l.table, l.columns)]} />
      <AppLink to={`/features/${encodeURIComponent(l.id)}`} className={cn("self-start text-xs text-accent-text underline-offset-2 hover:underline", focusRing)}>
        {t("features.impact.open", { name: l.name })}
      </AppLink>
    </Row>
  );
}

/**
 * 영향 분석 결과(짧은 보기 — 직접 영향 몇 줄, 나머지는 접힘). 누른 줄 바로 아래에 펼치고 스크롤은 그대로 둔다.
 * reveal(묻기·옛 주소에서 온 결과처럼 누른 줄이 없을 때)만 그 자리로 내려간다.
 */
function ImpactResult({ ws, f, run, reveal, title }: { ws: string; f: FeatureDetail; run: string; reveal: boolean; title?: string }) {
  const t = useT();
  const names = useResultNames(ws, f);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (reveal) { ref.current?.scrollIntoView?.({ block: "start", behavior: "smooth" }); }
  }, [run, reveal]);
  return (
    <div ref={ref} className="flex min-w-0 scroll-mt-16 flex-col gap-1">
      <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.change.result")}</h3>
      <ResultView ws={ws} runId={run} compact={{ nameOf: names.nameOf, title: (r) => title ?? names.title(r) }} />
    </div>
  );
}

/** 고칠 곳: 주 API 먼저, 그다음 많이 불리는 API, 그리고 이 기능을 부르는 화면. */
function placesOf(f: FeatureDetail): Array<{ kind: "api" | "screen"; label: string; file: string; target: string }> {
  const main = f.routes.find((r) => r.key === f.main);
  const apis = [...(main ? [main] : []), ...f.routes.filter((r) => r.key !== f.main)].slice(0, PLACE_APIS);
  // 같은 이름·같은 파일의 화면 여정이 여럿이면(버튼마다 하나) 한 번만
  const screens = (f.journeys ?? []).filter((j, i, all) => all.findIndex((o) => o.name === j.name || o.file === j.file) === i);
  return [
    ...apis.map((r) => ({ kind: "api" as const, label: r.label, file: "", target: r.target })),
    // 화면은 업무 이름(없으면 파일 이름을 작게) — 함수 이름은 쓰지 않는다
    ...screens.slice(0, PLACE_SCREENS).map((j) => ({ kind: "screen" as const, label: journeyName(j), file: j.file, target: j.file })),
  ];
}

/** 챙길 사람(최근 고친 사람)과 최근 변경. */
function People({ f }: { f: FeatureDetail }) {
  const t = useT();
  const people = f.people ?? [];
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-baseline gap-2">
        <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.change.people")}</h3>
        <span className="shrink-0 border border-line-subtle px-1 text-xs text-fg-muted">{t("features.page.change.people_scope")}</span>
      </div>
      {people.length === 0 ? <p className="text-sm text-fg-muted">{t("features.page.change.no_people")}</p> : (
        <ul className="flex flex-wrap gap-2">
          {people.map((p) => (
            <li key={p.name} className="flex items-baseline gap-2 border border-line bg-canvas px-2 py-1">
              <span className="text-sm text-fg">{p.name}</span>
              <span className="text-xs text-fg-muted">{p.commits > 0 ? commitsIn(f.window, p.commits) : t("features.page.change.why_owner")}</span>
            </li>
          ))}
        </ul>
      )}
      {/* 고친 사람이 있으면 그 칸이 이미 기간·커밋 수를 말한다 — 기록상 담당만 있을 때 왜(그 기간 커밋 0)를 보인다 */}
      {people.some((p) => p.commits > 0) ? null : <p className="text-xs text-fg-secondary">{commitsIn(f.window, f.changes)}</p>}
    </div>
  );
}

/** 고칠 곳마다 [이걸 바꾸면?] → 그 줄 바로 아래에 영향 분석 결과(주소·스크롤은 그대로). */
function Places({ ws, f }: { ws: string; f: FeatureDetail }) {
  const t = useT();
  const shared = useShownRunContext();
  const [mine, setMine] = useState<ShownRun | null>(null);
  const shown = shared ? shared.shown : mine;
  const show = shared ? shared.show : (run: string, at: string | null) => setMine({ run, at, reveal: at === null });
  const start = useStartImpact(ws);
  const [going, setGoing] = useState<string | null>(null);
  const places = placesOf(f).map((p) => ({ ...p, key: `${p.kind}:${p.target}:${p.label}` }));
  const go = (key: string, target: string) => {
    setGoing(key);
    start.mutate({ kind: "symbols", targets: [target] }, { onSuccess: (r) => show(r.id, key), onSettled: () => setGoing(null) });
  };
  const atRow = shown && places.some((p) => p.key === shown.at) ? shown.at : null;
  return (
    <>
      <div className="flex flex-col gap-1">
        <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.change.start")}</h3>
        <ul className="flex flex-col divide-y divide-line-subtle border border-line">
          {places.map((p) => (
            <li key={p.key} className="flex min-w-0 flex-col">
              <div className="flex min-h-touch min-w-0 items-center gap-3 px-3 py-1.5">
                <span className={KIND_CELL}>{t(p.kind === "api" ? "features.page.change.api" : "features.page.change.screen")}</span>
                {p.kind === "api"
                  ? <span className="min-w-0 flex-1 truncate font-mono text-sm text-fg">{p.label}</span>
                  : <PlaceName name={p.label} file={p.file} className="flex-1 font-normal" />}
                <Button size="sm" variant="secondary" disabled={start.isPending} onClick={() => go(p.key, p.target)}>
                  {going === p.key ? t("features.page.change.going") : t("features.page.change.go")}
                </Button>
              </div>
              {shown && atRow === p.key ? <div className="px-3 pb-3"><ImpactResult ws={ws} f={f} run={shown.run} reveal={false} title={p.kind === "api" ? t("features.impact.api", { api: p.label }) : p.label || fileName(p.file)} /></div> : null}
            </li>
          ))}
        </ul>
        {start.error ? <p role="alert" className="text-xs text-danger">{describeError(start.error)}</p> : null}
      </div>
      {shown && atRow === null ? <ImpactResult ws={ws} f={f} run={shown.run} reveal={shown.reveal} /> : null}
    </>
  );
}

/**
 * ② 이걸 바꾸면 영향: 데이터 한 줄 → 바로 영향(이 API 를 부르는 화면 · 같은 데이터를 쓰는 기능, 누르면 그 자리에서 경로)
 * → 같은 표를 읽기만 하는 기능(접힘) → 챙길 사람 → 고칠 곳마다 [이걸 바꾸면?].
 */
export function ImpactSection({ ws, f, className }: { ws: string; f: FeatureDetail; className: string }) {
  const t = useT();
  const data = f.impact?.data ?? [];
  const screens = f.impact?.screens ?? [];
  const direct = f.impact?.direct ?? [];
  const readers = f.impact?.readers ?? [];
  const end = mainData(t, data);
  return (
    <section aria-labelledby="feature-impact" className={className}>
      <h2 id="feature-impact" className="scroll-mt-16 text-lg font-semibold text-fg">{t("features.impact.title")}</h2>
      {data.length > 0 ? (
        <p className="text-sm text-fg"><span className="text-fg-secondary">{t("features.impact.data")} · </span>{dataLine(t, data)}</p>
      ) : null}
      {screens.length + direct.length === 0 ? <p className="text-sm text-fg-muted">{t("features.impact.none")}</p> : (
        <ul aria-label={t("features.impact.direct")} className="flex flex-col border border-line">
          {screens.map((s) => (
            <Row key={`${s.file}:${s.name}:${s.code ?? ""}`} kind={t("features.impact.screen")} name={<PlaceName name={s.name} file={s.file} />} why={t("features.impact.calls", { api: s.api })}>
              <Path parts={[codeName(s.file, s.code), s.api, end]} />
            </Row>
          ))}
          {direct.map((l) => <FeatureLinkRow key={l.id} l={l} />)}
        </ul>
      )}
      {readers.length > 0 ? (
        <details className="group">
          <summary className={cn("cursor-pointer text-sm text-fg-secondary", focusRing)}>{t("features.impact.readers", { count: readers.length })}</summary>
          <ul className="mt-2 flex flex-wrap gap-2">
            {readers.map((l) => (
              <li key={l.id}>
                <AppLink to={`/features/${encodeURIComponent(l.id)}`} title={cols(t, l.table, l.columns)}
                  className={cn("flex min-h-touch items-center border border-line bg-canvas px-2 py-1 text-xs text-fg hover:border-accent", focusRing)}>
                  {l.name}
                </AppLink>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
      <People f={f} />
      <Places ws={ws} f={f} />
    </section>
  );
}
