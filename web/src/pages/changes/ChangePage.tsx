import { useState, type ReactNode } from "react";
import { Badge, Button, Disclosure, EmptyState, ErrorState, InlineMessage, ListSkeleton } from "@wooo-jin/ui";
import { useOutletContext, useParams } from "react-router-dom";
import { useImpactRun } from "@/src/pages/code/impact/api";
import { ResultView } from "@/src/pages/code/impact/ResultView";
import { featureHref } from "@/src/pages/features/api";
import { ByFeature } from "@/src/pages/impact/ByFeature";
import { runHref } from "@/src/pages/impact/ImpactPage";
import { ApiError, describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { useChange, type Change, type ChangeBreak, type ChangeCommit, type ChangeFeature, type ChangedFeature, type ChangeLine, type ChangePart, type ChangeReach, type ChangeRenamed, type ChangeSymbol, type ChangeUser } from "./api";
import type { ChangesOutlet } from "./ChangesPage";
import { breakLabel, breakVerdict, changeTitle, groupChanged, pathOf, place, reachHow, shortPaths, shortSha, userResult, viaLabel, type BreakVerdict, type ChangedGroup } from "./format";

/** 바뀐 기능 줄마다 보이는 파일 수 — 나머지는 'n개 더' */
const SHOWN_FILES = 3;
/** 처음 보이는 커밋 수 */
const SHOWN_COMMITS = 10;
/** 추가·삭제 기능이 이 수 이하면 구성 요소를 펼쳐 둔다 */
const OPEN_PARTS = 3;
/** 바뀐 기능 묶음마다 처음 보이는 수 — 영향 구역이 첫 화면에서 밀려나지 않게 */
const SHOWN_FEATURES = 8;
/** 영향 받는 기능 카드 처음 보이는 수 */
const SHOWN_AFFECTED = 6;
/** 구성 요소 처음 보이는 수 — 나머지는 「n개 더 보기」 */
const SHOWN_PARTS = 12;
/** 깨지는 변경 처음 보이는 수 */
const SHOWN_BREAKS = 10;

const LINK = cn("inline-flex min-h-touch items-center text-sm text-accent-text underline-offset-2 hover:underline", focusRing);
const H2 = "text-base font-medium text-fg";
const H3 = "text-sm font-medium text-fg-secondary";

/** 상세 머리: 제목(저장소 · 브랜치 짧은커밋) · 범위 · 시각, 그 아래 한 줄 — 커밋 · 바뀐 파일 · 기여자 · 릴리즈 · 깨지는 변경(고쳐야 함), 다음 줄 — 기능 추가·삭제·이름 변경·개선 · 영향 기능(0인 것은 뺀다) */
function Head({ c }: { c: Change }) {
  const t = useT();
  const range = c.prevCommit ? `${shortSha(c.prevCommit)}..${shortSha(c.commit)}` : shortSha(c.commit);
  const commits = c.commits ?? [];
  const people = new Set(commits.map((x) => x.author).filter(Boolean)).size;
  const breaks = c.features?.breaking ?? [];
  const fix = breaks.filter((b) => breakVerdict(b) === "fix").length;
  const releases = c.releases ?? [];
  const change = c.kind === "change";
  const parts = change ? [
    t("changes.meta.commits", { count: c.commitCount }),
    c.files ? t("changes.head.files", { count: c.files }) : "",
    people > 0 ? t(commits.length < c.commitCount ? "changes.head.people_more" : "changes.head.people", { count: people }) : "",
  ].filter(Boolean) : [];
  const counts = change ? [
    c.added > 0 ? t("changes.meta.added", { count: c.added }) : "",
    c.removed > 0 ? t("changes.meta.removed", { count: c.removed }) : "",
    c.renamed > 0 ? t("changes.meta.renamed", { count: c.renamed }) : "",
    c.changed > 0 ? t("changes.meta.changed", { count: c.changed }) : "",
    c.affected > 0 ? t("changes.meta.affected", { count: c.affected }) : "",
  ].filter(Boolean) : [];
  const dot = <span aria-hidden="true">·</span>;
  return (
    <header aria-label={t("changes.summary.title")} className="flex min-w-0 flex-col gap-1">
      <h2 className="min-w-0 break-words text-xl font-semibold text-fg">{changeTitle(c)}</h2>
      <p className="flex flex-wrap items-center gap-x-2 text-sm text-fg-secondary">
        <code className="font-mono text-fg" title={c.prevCommit ? `${c.prevCommit}..${c.commit}` : c.commit}>{range}</code>
        {dot}
        <span>{formatTime(c.committedAt || c.recordedAt)}</span>
      </p>
      {change ? (
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-fg-secondary">
          {parts.map((x, i) => <span key={x} className="inline-flex items-center gap-2">{i > 0 ? dot : null}{x}</span>)}
          {releases.map((r) => <Badge key={r.kind + r.name} tone="informative" variant="weak">{r.name}</Badge>)}
          {c.moreReleases ? <span className="text-fg-muted">{t("changes.head.releases_more", { count: c.moreReleases })}</span> : null}
          {c.breaking > 0 ? (
            <span className={cn("inline-flex items-center gap-2", fix > 0 ? "text-danger" : "text-fg-secondary")}>{dot}{t("changes.head.breaking_fix", { count: c.breaking, fix })}</span>
          ) : null}
        </p>
      ) : null}
      {counts.length > 0 ? (
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-fg-secondary">
          {counts.map((x, i) => <span key={x} className="inline-flex items-center gap-2">{i > 0 ? dot : null}{x}</span>)}
        </p>
      ) : null}
    </header>
  );
}

/**
 * 묶음 하나: 앞 SHOWN_FEATURES 개 + 「n개 더」. title 이 없으면(묶음이 하나뿐) 소머리 없이 목록만.
 * cols: 넓은 폭에서 목록 전체가 「이름 | 파일」 두 칸 격자 — 파일 이름이 줄마다 같은 x 에서 시작한다(좁으면 흘려 쓴다).
 */
function FeatureGroup({ title, items, cols }: { title?: string; items: ReactNode[]; cols?: boolean }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const rest = items.length - SHOWN_FEATURES;
  return (
    <div className="flex min-w-0 flex-col gap-1">
      {title ? <h3 className={H3}>{title}</h3> : null}
      <ul className={cn("flex min-w-0 flex-col", cols && "md:grid md:grid-cols-[max-content_minmax(0,1fr)] md:gap-x-4")}>{all ? items : items.slice(0, SHOWN_FEATURES)}</ul>
      {/* 「n개 더」 글자를 목록 글자 왼쪽 끝에 — 공용 Button 안쪽 여백만큼 바깥 틀을 당긴다 */}
      {rest > 0 ? (
        <div className="-ml-3">
          <Button type="button" size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
            {all ? t("impact.features.less") : t("changes.features.more", { count: rest })}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function Files({ files }: { files: string[] }) {
  const t = useT();
  if (files.length === 0) { return null; }
  const names = shortPaths(files);
  const rest = files.slice(SHOWN_FILES);
  return (
    <span className="min-w-0 text-sm text-fg-muted">
      {files.slice(0, SHOWN_FILES).map((f, i) => <span key={f} title={f}>{i > 0 ? ", " : ""}{names[i]}</span>)}
      {rest.length > 0 ? <span title={rest.join("\n")}>{` · ${t("changes.files.more", { count: rest.length })}`}</span> : null}
    </span>
  );
}

/** 줄 번호 칸 하나(이전 또는 지금) */
const NUM = "w-10 shrink-0 select-none text-right text-fg-muted tabular-nums";

/** 코드 줄들: 이전·지금 줄 번호 두 칸 · -/+ · 코드. 건너뛴 자리(gap)에는 ⋯ 한 줄. */
function CodeLines({ lines, label }: { lines: ChangeLine[]; label?: string }) {
  if (lines.length === 0) { return null; }
  return (
    <pre aria-label={label} className="min-w-0 overflow-x-auto bg-canvas-subtle py-1 font-mono text-xs leading-5 text-fg">
      {lines.map((l, i) => (
        <div key={i}>
          {l.gap ? <div aria-hidden="true" className="flex min-w-max gap-2 px-2 text-fg-muted"><span className={NUM}>⋯</span><span className={NUM}>⋯</span></div> : null}
          <div className={cn("flex min-w-max gap-2 px-2", l.op === "-" ? "bg-danger-subtle" : "bg-success-subtle")}>
            <span aria-hidden="true" className={NUM}>{l.op === "-" ? l.old : ""}</span>
            <span aria-hidden="true" className={NUM}>{l.op === "+" ? l.new : ""}</span>
            <span className="select-none text-fg-muted">{l.op}</span>
            <span className="whitespace-pre">{l.text}</span>
          </div>
        </div>
      ))}
    </pre>
  );
}

/** 코드 한 줄(쓰는 곳·구성 요소의 그 줄) */
function CodeText({ text }: { text?: string }) {
  if (!text) { return null; }
  return <code className="block min-w-0 overflow-x-auto whitespace-pre bg-canvas-subtle px-2 py-1 font-mono text-xs text-fg">{text}</code>;
}

/**
 * 바뀐 함수·핸들러 하나: 이름 · 종류 · 경로:줄, 그 아래 바뀐 줄(- 이전 / + 지금).
 * 줄 번호는 이전·지금 두 칸, 바뀌지 않은 줄을 건너뛴 자리에는 ⋯ 한 줄.
 */
function SymbolChange({ s }: { s: ChangeSymbol }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-col gap-1">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-sm">
        <code className="font-mono text-fg">{s.name}</code>
        <span className="min-w-0 break-all text-fg-muted" title={pathOf(s.file)}>{[s.kind, place(s.file, s.line)].filter(Boolean).join(" · ")}</span>
        {s.new ? <span className="text-fg-muted">{t("changes.symbol.new")}</span> : null}
      </div>
      <CodeLines lines={s.lines ?? []} />
      {s.more ? <span className="text-xs text-fg-muted">{t("changes.lines.more", { count: s.more })}</span> : null}
    </li>
  );
}

/** 바뀐 코드를 쓰는 곳 하나: 경로:줄 · 심볼 — 이어지는 방식 · 바뀐 심볼 사용 */
function ReachRow({ r }: { r: ChangeReach }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 py-1 text-sm">
      <span className="min-w-0 break-all font-mono text-fg" title={r.file}>{place(r.file, r.line)}</span>
      {r.symbol ? <code className="font-mono text-fg-secondary">{r.symbol}</code> : null}
      <span className="text-fg-muted">{reachHow(r, t)}</span>
    </li>
  );
}

/**
 * 개선 항목 하나(바뀐 심볼이 같은 기능들): 기능 이름들 · 바뀐 파일 · 판정(바깥에서 쓰는 곳 n / 없음 — 바뀐 파일 밖 2단계까지 찾는다),
 * 펼치면(바뀐 코드 n) 바뀐 코드(줄 전후)와 그 코드를 쓰는 곳.
 */
function ChangedItem({ g, open }: { g: ChangedGroup; open: boolean }) {
  const t = useT();
  const f = g.head;
  const symbols = f.symbols ?? [];
  // 묶인 기능들의 영향 받을 수 있는 곳을 한 번씩
  const reaches = [...new Map(g.features.flatMap((x) => x.reaches ?? []).map((r) => [`${r.file}#${r.symbol ?? ""}#${r.line ?? 0}`, r])).values()];
  const nSymbols = symbols.length + (f.moreSymbols ?? 0);
  const nReaches = reaches.length + Math.max(0, ...g.features.map((x) => x.moreReaches ?? 0));
  return (
    <li className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3">
        <span className="flex min-w-0 flex-wrap items-center gap-x-1">
          {g.features.map((x, i) => (
            <span key={x.id} className="inline-flex items-center">
              {i > 0 ? <span aria-hidden="true" className="mr-1 text-fg-muted">·</span> : null}
              <AppLink to={featureHref(x.id)} className={LINK}>{x.name}</AppLink>
            </span>
          ))}
        </span>
        <Files files={g.files} />
        {nSymbols > 0 ? (
          <Badge tone={nReaches > 0 ? "warning" : "neutral"} variant="weak">
            {nReaches > 0 ? t("changes.detail.uses", { count: nReaches }) : t("changes.detail.unused")}
          </Badge>
        ) : null}
      </div>
      {nSymbols + nReaches > 0 ? (
        <Disclosure title={t("changes.detail.code", { count: nSymbols })} defaultOpen={open}>
          <div className="flex min-w-0 flex-col gap-3 pb-2">
            {symbols.length > 0 ? (
              <ul className="flex min-w-0 flex-col gap-3">{symbols.map((s) => <SymbolChange key={`${s.file}#${s.name}#${s.line ?? 0}`} s={s} />)}</ul>
            ) : null}
            {f.moreSymbols ? <span className="text-xs text-fg-muted">{t("changes.symbol.more", { count: f.moreSymbols })}</span> : null}
            <div className="flex min-w-0 flex-col gap-1">
              <h4 className="text-sm font-medium text-fg-secondary">{t("changes.reach.title")}</h4>
              {reaches.length > 0 ? (
                <ul className="flex min-w-0 flex-col">{reaches.map((r) => <ReachRow key={`${r.file}#${r.symbol ?? ""}#${r.line ?? 0}`} r={r} />)}</ul>
              ) : <p className="text-sm text-fg-muted">{t("changes.reach.none")}</p>}
              {f.moreReaches ? <span className="text-xs text-fg-muted">{t("changes.reach.more", { count: f.moreReaches })}</span> : null}
            </div>
          </div>
        </Disclosure>
      ) : null}
    </li>
  );
}

const PART_KIND: Record<ChangePart["kind"], "changes.part.screen" | "changes.part.route" | "changes.part.function" | "changes.part.table"> = {
  screen: "changes.part.screen", route: "changes.part.route", function: "changes.part.function", table: "changes.part.table",
};

/** 구성 요소 하나: 종류 · 이름 · 경로:줄, 그 아래 그 줄의 코드 */
function PartRow({ p }: { p: ChangePart }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-sm">
        <span className="shrink-0 text-fg-secondary">{t(PART_KIND[p.kind])}</span>
        <code className="min-w-0 break-all font-mono text-fg">{p.name}</code>
        <span className="min-w-0 break-all text-fg-muted" title={p.file}>{place(p.file, p.line)}</span>
      </div>
      <CodeText text={p.text} />
    </li>
  );
}

/** 구성 요소 목록(펼침): 화면 · API 라우트 · 함수 · 표, 나머지 수 */
function Parts({ f, open }: { f: ChangeFeature; open: boolean }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const parts = f.parts ?? [];
  const total = parts.length + (f.moreParts ?? 0);
  if (total === 0) { return null; }
  const rest = parts.length - SHOWN_PARTS;
  const shown = all || rest <= 0;
  return (
    <Disclosure title={t("changes.parts.title", { count: total })} defaultOpen={open}>
      <ul className="flex min-w-0 flex-col pb-1">
        {(shown ? parts : parts.slice(0, SHOWN_PARTS)).map((p) => <PartRow key={`${p.kind}#${p.name}#${p.file}#${p.line ?? 0}`} p={p} />)}
      </ul>
      {!shown ? <div className="-ml-3"><Button type="button" size="sm" variant="ghost" onClick={() => setAll(true)}>{t("changes.breaking.more", { count: rest })}</Button></div> : null}
      {shown && f.moreParts ? <span className="text-xs text-fg-muted">{t("changes.files.more", { count: f.moreParts })}</span> : null}
    </Disclosure>
  );
}

/** 추가된 기능: 이름(기능 페이지) · 파일, 지금 구성 요소 */
function AddedItem({ f, open }: { f: ChangeFeature; open: boolean }) {
  return (
    <li className="flex min-w-0 flex-col py-1">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3">
        <AppLink to={featureHref(f.id)} className={LINK}>{f.name}</AppLink>
        <Files files={f.files ?? []} />
      </div>
      <Parts f={f} open={open} />
    </li>
  );
}

/** 삭제된 기능: 이름 · 이전 파일 · 판정, 이전 구성 요소와 그것을 쓰던 곳(아직 쓰면 코드 줄과 함께) */
function RemovedItem({ f, open }: { f: ChangeFeature; open: boolean }) {
  const t = useT();
  const users = f.users ?? [];
  const still = users.filter((u) => u.still).length;
  return (
    <li className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex min-h-touch min-w-0 flex-wrap items-center gap-x-3">
        <span className="text-sm text-fg">{f.name}</span>
        <Files files={f.files ?? []} />
        {still > 0 ? <Badge tone="critical" variant="weak">{t("changes.verdict.fix")}</Badge> : null}
      </div>
      {users.length > 0 ? (
        <div className="flex min-w-0 flex-col">
          <h4 className={H3}>{t("changes.breaking.users", { count: users.length + (f.moreUsers ?? 0) })}</h4>
          <ul className="flex min-w-0 flex-col">{users.map((u) => <UserRow key={`${u.file}#${u.line ?? 0}`} u={u} />)}</ul>
          {f.moreUsers ? <span className="text-xs text-fg-muted">{t("changes.reach.more", { count: f.moreUsers })}</span> : null}
        </div>
      ) : null}
      <Parts f={f} open={open} />
    </li>
  );
}

/** ③ 바뀐 기능: 추가(파일) · 삭제(이전 파일) · 이름 변경(이전 → 지금) · 개선(바뀐 코드·영향 받을 수 있는 곳). 빈 묶음은 머리도 없다. */
function ChangedFeatures({ c }: { c: Change }) {
  const t = useT();
  const added: ChangeFeature[] = c.features?.added ?? [];
  const removed: ChangeFeature[] = c.features?.removed ?? [];
  const renamed: ChangeRenamed[] = c.features?.renamed ?? [];
  const changed: ChangedFeature[] = c.features?.changed ?? [];
  const title = t("changes.features.title");
  const total = added.length + removed.length + renamed.length + changed.length;
  // 묶음이 하나뿐이면 소머리(「개선 21」)는 제목을 되풀이할 뿐 — 건수는 제목 옆에
  const several = [added, removed, renamed, changed].filter((l) => l.length > 0).length > 1;
  const head = (key: "changes.features.added" | "changes.features.removed" | "changes.features.renamed" | "changes.features.changed", n: number) => (several ? `${t(key)} ${n}` : undefined);
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-3">
      <h2 className={H2}>{title}{total > 0 ? <span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{total}</span> : null}</h2>
      {total === 0 ? <p className="text-sm text-fg-muted">{t("changes.features.none")}</p> : null}
      {added.length > 0 ? (
        <FeatureGroup title={head("changes.features.added", added.length)} items={added.map((f) => <AddedItem key={f.id} f={f} open={added.length <= OPEN_PARTS} />)} />
      ) : null}
      {removed.length > 0 ? (
        <FeatureGroup title={head("changes.features.removed", removed.length)} items={removed.map((f) => <RemovedItem key={f.id} f={f} open={removed.length <= OPEN_PARTS} />)} />
      ) : null}
      {renamed.length > 0 ? (
        <FeatureGroup title={head("changes.features.renamed", renamed.length)} items={renamed.map((r) => (
          <li key={r.id} className="flex min-w-0 flex-wrap items-center gap-x-2 text-sm">
            <span className="text-fg-muted">{r.prevName}</span>
            <span aria-hidden="true" className="text-fg-muted">→</span>
            <AppLink to={featureHref(r.id)} className={LINK}>{r.name}</AppLink>
          </li>
        ))} />
      ) : null}
      {changed.length > 0 ? (
        <FeatureGroup title={head("changes.features.changed", changed.length)} items={groupChanged(changed).map((g, i) => <ChangedItem key={g.head.id} g={g} open={i === 0} />)} />
      ) : null}
    </section>
  );
}

/**
 * 쓰던 곳 하나: 경로:줄 · 심볼 · 이어지는 방식 · 「아직 씀」/「이제 안 씀」, 그 아래 그 줄의 코드(아직 쓰면 지금 줄, 아니면 이전 줄)와
 * 아직 쓰면 결과 한 줄(result — 코드 줄이 있을 때만).
 */
function UserRow({ u, result }: { u: ChangeUser; result?: string }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-sm">
        <span className="min-w-0 break-all font-mono text-fg" title={u.file}>{place(u.file, u.line)}</span>
        {u.symbol ? <code className="font-mono text-fg-secondary">{u.symbol}</code> : null}
        <span className="text-fg-muted">{viaLabel(u.via, t)}</span>
        {u.still ? <span className="text-danger">{t("changes.breaking.still")}</span> : <span className="text-fg-muted">{t("changes.breaking.gone")}</span>}
      </div>
      <CodeText text={u.text} />
      {result ? <p className="text-sm text-danger">{result}</p> : null}
    </li>
  );
}

const VERDICT: Record<BreakVerdict, { key: "changes.verdict.fix" | "changes.verdict.none" | "changes.verdict.unchecked"; tone: "critical" | "positive" | "neutral" }> = {
  fix: { key: "changes.verdict.fix", tone: "critical" },
  none: { key: "changes.verdict.none", tone: "positive" },
  unchecked: { key: "changes.verdict.unchecked", tone: "neutral" },
};

/**
 * 깨지는 변경 하나: 판정(고쳐야 함 · 영향 없음 · 확인 못 함) · 종류·변화 · 이름(→ 새 이름) · 경로:줄,
 * 그 아래 변경 전 코드(- 줄, 이름이 바뀐 것은 + 지금 줄)와 쓰던 곳(코드 줄·결과) — 펼치지 않아도 보인다.
 * 쓰던 곳이 없으면 찾은 범위를 밝힌 한 줄(라우트는 모든 저장소, 나머지는 이 저장소 안).
 */
function BreakRow({ b }: { b: ChangeBreak }) {
  const t = useT();
  const users = b.users ?? [];
  const total = users.length + (b.moreUsers ?? 0);
  const v = VERDICT[breakVerdict(b)];
  const code = [...(b.was ?? []), ...(b.is ?? [])];
  return (
    <li className="flex min-w-0 flex-col gap-2 py-3">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <Badge tone={v.tone} variant="weak">{t(v.key)}</Badge>
        <span className="shrink-0 text-danger">{breakLabel(b, t)}</span>
        <code className="min-w-0 break-all font-mono text-fg">{b.to ? `${b.name} → ${b.to}` : b.name}</code>
        <span className="min-w-0 break-all text-fg-muted" title={b.file}>{place(b.file, b.line)}</span>
      </div>
      <CodeLines lines={code} label={t("changes.breaking.code")} />
      {b.wasMore ? <span className="text-xs text-fg-muted">{t("changes.lines.more", { count: b.wasMore })}</span> : null}
      {total === 0 ? (
        <p className="text-sm text-fg-muted">
          {t(!b.checked ? "changes.breaking.unchecked" : b.kind === "route" ? "changes.breaking.no_users" : "changes.breaking.no_users_repo")}
        </p>
      ) : (
        <div className="flex min-w-0 flex-col">
          <h4 className={H3}>
            {t("changes.breaking.users", { count: total })}
            {b.still ? <span className="ml-2 text-danger">{t("changes.breaking.still_count", { count: b.still })}</span> : null}
          </h4>
          <ul className="flex min-w-0 flex-col">{users.map((u) => <UserRow key={`${u.file}#${u.line ?? 0}`} u={u} result={userResult(b, u, t)} />)}</ul>
          {b.moreUsers ? <span className="text-xs text-fg-muted">{t("changes.reach.more", { count: b.moreUsers })}</span> : null}
        </div>
      )}
    </li>
  );
}

const VERDICT_ORDER: Record<BreakVerdict, number> = { fix: 0, none: 1, unchecked: 2 };

/**
 * ② 깨지는 변경: 라우트 삭제·경로 바뀜, 표·칼럼 삭제·이름 바뀜, 내보낸 이름 삭제·이름 바뀜 — 고쳐야 할 것 먼저. 없으면 구역도 없다.
 * 머리 수는 저장 상한(서버 BreaksKept)으로 빠진 것까지 — 목록을 다 보이면 그 수를 한 줄로 밝힌다.
 */
function Breaking({ c }: { c: Change }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const list = [...(c.features?.breaking ?? [])].sort((x, y) => VERDICT_ORDER[breakVerdict(x)] - VERDICT_ORDER[breakVerdict(y)]);
  if (list.length === 0) { return null; }
  const title = t("changes.breaking.title");
  const cut = c.features?.breaksMore ?? 0;
  const total = list.length + cut;
  const rest = list.length - SHOWN_BREAKS;
  const shown = all || rest <= 0;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className={H2}>{title}<span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{total}</span></h2>
      <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
        {(shown ? list : list.slice(0, SHOWN_BREAKS)).map((b) => <BreakRow key={`${b.kind}:${b.name}:${b.file}`} b={b} />)}
      </ul>
      {!shown ? <div className="-ml-3"><Button type="button" size="sm" variant="ghost" onClick={() => setAll(true)}>{t("changes.breaking.more", { count: rest })}</Button></div> : null}
      {shown && cut > 0 ? <p className="text-xs text-fg-muted">{t("changes.breaking.cut", { count: cut })}</p> : null}
    </section>
  );
}

/** ④ 영향 받는 기능: 변경 영향 결과 화면과 같은 방식(끝났고 코드 변경이 있으면 기능별, 아니면 결과 상태). */
function Affected({ ws, runId, changedIds }: { ws: string; runId: string; changedIds: ReadonlySet<string> }) {
  const t = useT();
  const q = useImpactRun(ws, runId);
  const run = q.data;
  const title = t("changes.impact.title");
  const full = <div><AppLink to={runHref(runId)} className={LINK}>{t("changes.impact.full")}</AppLink></div>;
  if (q.isLoading) { return <ListSkeleton rows={3} />; }
  if (!run) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (run.state === "done" && run.graph && !run.graph.noCodeChange) {
    // 기능별 영향(ByFeature)이 이 구역의 머리를 그린다
    return <div className="flex min-w-0 flex-col gap-2"><ByFeature ws={ws} graph={run.graph} title={title} limit={SHOWN_AFFECTED} changedIds={changedIds} changedLabel={t("changes.impact.changed")} />{full}</div>;
  }
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className={H2}>{title}</h2>
      <ResultView ws={ws} runId={runId} />
      {full}
    </section>
  );
}

function CommitRow({ c }: { c: ChangeCommit }) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 py-2 text-sm">
      <code className="font-mono text-fg-muted" title={c.sha}>{shortSha(c.sha)}</code>
      <span className="min-w-0 break-words text-fg">{c.subject}</span>
      <span className="text-fg-muted">{[c.author, formatTime(c.at)].filter(Boolean).join(" · ")}</span>
    </li>
  );
}

/** ⑤ 커밋: 짧은 sha · 제목 · 작성자 · 시각. 10개 넘으면 'n개 더'로 펼친다. */
function Commits({ list }: { list: ChangeCommit[] }) {
  const t = useT();
  const [all, setAll] = useState(false);
  if (list.length === 0) { return null; }
  const title = t("changes.commits.title");
  const rest = list.length - SHOWN_COMMITS;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className={H2}>{title}<span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{list.length}</span></h2>
      <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
        {(all ? list : list.slice(0, SHOWN_COMMITS)).map((c) => <CommitRow key={c.sha} c={c} />)}
      </ul>
      {rest > 0 && !all ? <div className="-ml-3"><Button type="button" size="sm" variant="ghost" onClick={() => setAll(true)}>{t("changes.commits.more", { count: rest })}</Button></div> : null}
    </section>
  );
}

/**
 * 변경 기록 하나(오른쪽 상세 — `/changes/:id`, 주소에 없으면 가장 최근 기록): 머리 → 깨지는 변경 → 바뀐 기능(추가·삭제·이름 변경·개선) → 영향 받는 기능 → 커밋.
 * 첫 기록(kind start)은 비교할 이전 기록이 없어 바뀐 기능·영향 대신 한 줄.
 */
export function ChangePage() {
  const { id: param } = useParams();
  const outlet = useOutletContext<ChangesOutlet | undefined>();
  const id = param ?? outlet?.latest ?? "";
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? "";
  const q = useChange(ws || null, id);
  const c = q.data;
  usePageActions(null);
  if (!id) { return null; }
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  // 없는 기록(지워졌거나 잘못된 주소)은 다시 시도해도 같다 — 목록으로 돌려보낸다
  const missing = q.error instanceof ApiError && q.error.status === 404;
  if (q.error && !c && !missing) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (!c) {
    return <EmptyState title={t("changes.not_found")} action={<Button asChild variant="secondary"><AppLink to="/changes">{t("app.section.changes")}</AppLink></Button>} />;
  }
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Head c={c} />
      {c.error ? <InlineMessage tone="danger">{c.error}</InlineMessage> : null}
      {c.kind === "start" ? <p className="text-sm text-fg-secondary">{t("changes.start")}</p> : (
        <>
          <Breaking c={c} />
          <ChangedFeatures c={c} />
          {c.impactRunId ? <Affected ws={ws} runId={c.impactRunId} changedIds={new Set([...(c.features?.added ?? []), ...(c.features?.changed ?? [])].map((f) => f.id))} /> : (
            <section aria-label={t("changes.impact.title")} className="flex min-w-0 flex-col gap-2">
              <h2 className={H2}>{t("changes.impact.title")}</h2>
              <p className="text-sm text-fg-muted">{t("changes.impact.none")}</p>
            </section>
          )}
        </>
      )}
      <Commits list={c.commits ?? []} />
    </div>
  );
}
