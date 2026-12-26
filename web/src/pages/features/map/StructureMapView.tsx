import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Select, TextField } from "@forgen-team/ui";
import { useImpactRun } from "@/src/pages/code/impact/api";
import { changeHref, useChange, useChanges } from "@/src/pages/changes/api";
import { shortSha } from "@/src/pages/changes/format";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import { LINE_COLOR, LINE_DASH, StructureBoard, type BoxMark } from "./StructureBoard";
import type { Box, Line, Structure } from "./structureApi";
import { LINE_KINDS, MORE_BOX, askQuestion, changeMarks, columnsOf, foldExt, isApp, linesOf, type AskTarget, type ImpactReach } from "./structureModel";

/** 변경 강조 고르기에 보일 최근 기록 수 */
const CHANGES_SHOWN = 30;
const ITEMS_SHOWN = 5;

/**
 * 구조 지도 — 기능 지도 `/map` 의 맨 위 단계(2026-12-18 오너).
 * 상자: 사용자 유형·앱(화면·서버·공용)·DB·외부 서비스. 선: HTTP·DB·이벤트/큐(·사용·코드 가져다 씀).
 * 상자·선을 누르면 오른쪽에 그것의 내용과 묻기, 앱 상자를 두 번 누르면(또는 [앱 안으로]) 그 앱의 기능 지도(`?app=`).
 * 변경 기록 한 건을 고르면(`?change=`) 바뀐 앱과 영향이 닿은 곳을 강조한다.
 */
export function StructureMapView({ ws, data, onEnter }: { ws: string; data: Structure; onEnter: (box: Box) => void }) {
  const t = useT();
  const [params, setParams] = useSearchParams();
  const byId = useMemo(() => new Map(data.nodes.map((n) => [n.id, n])), [data.nodes]);
  const allColumns = useMemo(() => columnsOf(data), [data]);
  const allLines = useMemo(() => data.edges.filter((e) => byId.has(e.from) && byId.has(e.to)), [data.edges, byId]);
  const sel = params.get("s");
  const box = sel ? byId.get(sel) : undefined;
  const line = sel && !box ? allLines.find((l) => l.id === sel) : undefined;
  const [extOpen, setExtOpen] = useState(false);
  const changeId = params.get("change") ?? "";

  const setParam = (key: string, value: string | null) => {
    const next = new URLSearchParams(params);
    if (value) { next.set(key, value); } else { next.delete(key); }
    setParams(next, { replace: true });
  };
  const pick = (id: string | null) => setParam("s", id && id !== sel ? id : null);

  // Esc 로 고른 것을 푼다
  const clearRef = useRef(() => setParam("s", null));
  clearRef.current = () => setParam("s", null);
  useEffect(() => {
    if (!sel) { return; }
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape" && !e.defaultPrevented) { clearRef.current(); } };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [sel]);

  const change = useChange(ws, changeId);
  const run = useImpactRun(ws, change.data?.impactRunId || null);
  const marksOfChange = useMemo(() => {
    if (!changeId || !change.data) { return null; }
    const g = run.data?.graph;
    const reach: ImpactReach[] = g ? [...g.seeds, ...g.nodes, ...g.uses] : [];
    return changeMarks(data, change.data.sourceId, reach);
  }, [changeId, change.data, run.data, data]);

  // 외부 서비스는 부르는 파일이 많은 것만 상자로 두고 나머지는 「N개 더」로 접는다 — 고른 것·강조된 것은 접지 않는다.
  const { columns, lines } = useMemo(() => {
    const pinned = new Set<string>([...(marksOfChange?.changed ?? []), ...(marksOfChange?.reached ?? [])]);
    if (box) { pinned.add(box.id); }
    if (line) { pinned.add(line.from); pinned.add(line.to); }
    return foldExt(allColumns, allLines, extOpen, pinned);
  }, [allColumns, allLines, extOpen, marksOfChange, box, line]);

  // 진하게 그릴 선: 고른 상자에 닿는 선 · 변경 강조 선
  const strong = useMemo(() => {
    if (box) { return new Set(lines.filter((l) => l.from === box.id || l.to === box.id).map((l) => l.id)); }
    if (line) { return new Set([line.id]); }
    return marksOfChange ? marksOfChange.lines : null;
  }, [box, line, lines, marksOfChange]);
  const near = useMemo(() => {
    if (!strong) { return null; }
    const s = new Set<string>();
    for (const l of lines) { if (strong.has(l.id)) { s.add(l.from); s.add(l.to); } }
    return s;
  }, [strong, lines]);
  const marks = (id: string): BoxMark => ({
    selected: id === box?.id,
    changed: marksOfChange?.changed.has(id),
    reached: marksOfChange?.reached.has(id),
    dim: near ? !near.has(id) && id !== box?.id : false,
  });

  const ask = box || line ? <AskForm key={box?.id ?? line?.id} target={box ? { kind: "box", box } : { kind: "line", line: line as Line, from: byId.get(line?.from ?? ""), to: byId.get(line?.to ?? "") }} /> : null;

  return (
    <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_24rem]">
      <div className="flex min-w-0 flex-col gap-3">
        <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
          <Legend />
          <ChangePicker ws={ws} value={changeId} onChange={(id) => setParam("change", id || null)} />
        </div>
        <StructureBoard columns={columns} lines={lines} strong={strong} selectedLine={line?.id ?? null} marks={marks}
          onBox={(b) => (b.id === MORE_BOX ? setExtOpen(!extOpen) : pick(b.id))} onEnter={onEnter}
          onLine={(l) => (l.from === MORE_BOX || l.to === MORE_BOX ? setExtOpen(true) : pick(l.id))} />
      </div>
      <section aria-labelledby="structure-panel" className="flex min-w-0 flex-col self-start border border-line bg-canvas-elevated xl:sticky xl:top-16 xl:max-h-[calc(100vh-5rem)] xl:overflow-y-auto">
        {box ? (
          <BoxPanel box={box} lines={allLines} byId={byId} users={data.users} onLine={(l) => pick(l.id)} onEnter={onEnter} onClear={() => pick(null)} ask={ask} />
        ) : line ? (
          <LinePanel line={line} byId={byId} onBox={(id) => pick(id)} onClear={() => pick(null)} ask={ask} />
        ) : changeId ? (
          <ChangePanel loading={change.isLoading || run.isLoading} changeId={changeId} change={change.data} marks={marksOfChange} byId={byId} onBox={(id) => pick(id)} />
        ) : (
          <PanelHead title={t("features.structure.title")}>
            <p className="text-sm text-fg-secondary">{t("features.structure.totals", {
              apps: data.nodes.filter((n) => isApp(n.kind)).length, db: data.nodes.filter((n) => n.kind === "db").length,
              ext: data.nodes.filter((n) => n.kind === "ext").length, users: data.nodes.filter((n) => n.kind === "user").length,
            })}</p>
          </PanelHead>
        )}
      </section>
      {box || line ? (
        // 좁은 폭에서는 패널이 지도 아래에 있어 고른 것이 보이지 않는다 — 기능 지도(MapView)처럼 아래에 고른 것과 패널로 가는 줄을 띄운다.
        <div className="sticky bottom-0 z-20 flex items-center gap-3 border-t border-line bg-canvas-elevated px-4 py-2 xl:hidden">
          <span className="min-w-0 flex-1 truncate text-sm font-semibold text-fg">{box ? box.name : `${byId.get(line?.from ?? "")?.name ?? line?.from} → ${byId.get(line?.to ?? "")?.name ?? line?.to}`}</span>
          <Button variant="secondary" size="sm" onClick={() => document.getElementById("structure-panel")?.scrollIntoView({ behavior: "smooth", block: "start" })}>
            {t("features.structure.to_panel")}
          </Button>
          <Button variant="ghost" size="sm" onClick={() => pick(null)}>{t("features.structure.clear")}</Button>
        </div>
      ) : null}
    </div>
  );
}

function Legend() {
  const t = useT();
  return (
    <ul aria-label={t("features.structure.legend")} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-secondary">
      {LINE_KINDS.map((k) => (
        <li key={k} className="flex items-center gap-1">
          <svg aria-hidden="true" width="20" height="8" className="shrink-0">
            <line x1="0" y1="4" x2="20" y2="4" stroke={LINE_COLOR[k]} strokeWidth="2" strokeDasharray={LINE_DASH[k]} />
          </svg>
          <span>{t(`features.structure.line.${k}` as MessageKey)}</span>
        </li>
      ))}
    </ul>
  );
}

function ChangePicker({ ws, value, onChange }: { ws: string; value: string; onChange: (id: string) => void }) {
  const t = useT();
  const list = useChanges(ws);
  const items = (list.data ?? []).filter((c) => c.kind === "change").slice(0, CHANGES_SHOWN);
  const options = [{ value: "", label: t("features.structure.change.none") },
    ...items.map((c) => ({ value: c.id, label: t("features.structure.change.option", { repo: c.repo, commit: shortSha(c.commit), date: formatTime(c.committedAt || c.recordedAt) }) }))];
  // 목록에 없는 기록(주소로 들어온 오래된 것)도 고른 값으로 보이게
  if (value && !options.some((o) => o.value === value)) { options.push({ value, label: value }); }
  const chosen = options.find((o) => o.value === value)?.label;
  return (
    <div className="w-full max-w-xl" title={value ? chosen : undefined}>
      <Select label={t("features.structure.change.label")} options={options} value={value} onValueChange={onChange} disabled={list.isLoading || items.length === 0} />
    </div>
  );
}

function PanelHead({ title, kind, onClear, children }: { title: string; kind?: string; onClear?: () => void; children?: React.ReactNode }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-3 border-b border-line px-4 py-3">
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-1">
          {kind ? <span className="text-xs text-fg-muted">{kind}</span> : null}
          <h2 id="structure-panel" className="scroll-mt-28 break-words text-sm font-semibold text-fg">{title}</h2>
        </div>
        {onClear ? <Button variant="ghost" size="sm" onClick={onClear}>{t("features.structure.clear")}</Button> : null}
      </div>
      {children}
    </div>
  );
}

function Fact({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3 text-sm">
      <dt className="shrink-0 text-fg-secondary">{label}</dt>
      <dd className="min-w-0 truncate text-right text-fg">{value}</dd>
    </div>
  );
}

function BoxPanel({ box, lines, byId, users, onLine, onEnter, onClear, ask }: {
  box: Box; lines: Line[]; byId: Map<string, Box>; users: Structure["users"]; onLine: (l: Line) => void; onEnter: (b: Box) => void; onClear: () => void; ask: React.ReactNode;
}) {
  const t = useT();
  const { out, in: inn } = linesOf(lines, box.id);
  const user = box.kind === "user" ? users.find((u) => u.id === box.id) : undefined;
  return (
    <>
      <PanelHead title={box.name} kind={t(`features.structure.kind.${box.kind}` as MessageKey)} onClear={onClear}>
        {isApp(box.kind) ? <Button variant="secondary" size="sm" className="self-start" onClick={() => onEnter(box)}>{t("features.structure.enter")}</Button> : null}
        {user ? <AppLink to="/settings/users" className={cn("self-start text-xs text-accent hover:underline", focusRing)}>{t("features.structure.edit_users")}</AppLink> : null}
      </PanelHead>
      {ask}
      <div className="flex flex-col gap-4 px-4 py-3">
        {box.kind !== "user" ? (
          <dl className="flex flex-col gap-1">
            {box.files > 0 ? <Fact label={t("features.structure.files")} value={box.files} /> : null}
            {box.routes > 0 ? <Fact label={t("features.structure.routes")} value={box.routes} /> : null}
            {box.called > 0 ? <Fact label={t("features.structure.called")} value={box.called} /> : null}
            {(box.owners ?? []).length > 0 ? <Fact label={t("features.structure.owners")} value={(box.owners ?? []).join(", ")} /> : null}
          </dl>
        ) : null}
        {user && user.evidence.length > 0 ? (
          <div className="flex flex-col gap-1">
            <h3 className="text-xs font-semibold text-fg-secondary">{t("features.structure.evidence")}</h3>
            <ul className="flex flex-col gap-1 text-sm text-fg">{user.evidence.map((e) => <li key={e}>{e}</li>)}</ul>
          </div>
        ) : null}
        {(box.items ?? []).length > 0 ? (
          <div className="flex flex-col gap-1">
            <h3 className="text-xs font-semibold text-fg-secondary">{t("features.structure.items")}</h3>
            <ul className="flex flex-col gap-1">
              {(box.items ?? []).slice(0, ITEMS_SHOWN).map((i) => (
                <li key={`${i.label}:${i.sub ?? ""}`} className="flex min-w-0 items-baseline gap-2 text-sm">
                  <code className="min-w-0 flex-1 truncate text-fg" title={i.sub}>{i.label}</code>
                  {i.count > 0 ? <span className="shrink-0 tabular-nums text-xs text-fg-muted">{i.count}</span> : null}
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {[{ key: "out" as const, list: out, end: (l: Line) => l.to }, { key: "in" as const, list: inn, end: (l: Line) => l.from }].map(({ key, list, end }) => list.length === 0 ? null : (
          <div key={key} className="flex flex-col gap-1">
            <h3 className="text-xs font-semibold text-fg-secondary">{t(`features.structure.${key}`, { count: list.length })}</h3>
            <ul className="flex flex-col">
              {list.map((l) => (
                <li key={l.id}>
                  <button type="button" onClick={() => onLine(l)}
                    className={cn("flex w-full min-w-0 items-center gap-2 py-1 text-left text-sm hover:bg-canvas-hover", focusRing)}>
                    <svg aria-hidden="true" width="16" height="8" className="shrink-0">
                      <line x1="0" y1="4" x2="16" y2="4" stroke={LINE_COLOR[l.kind]} strokeWidth="2" strokeDasharray={LINE_DASH[l.kind]} />
                    </svg>
                    <span className="min-w-0 flex-1 truncate text-fg">{byId.get(end(l))?.name ?? end(l)}</span>
                    <span className="shrink-0 text-xs text-fg-muted">{t(`features.structure.line.${l.kind}` as MessageKey)}</span>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
    </>
  );
}

function LinePanel({ line, byId, onBox, onClear, ask }: { line: Line; byId: Map<string, Box>; onBox: (id: string) => void; onClear: () => void; ask: React.ReactNode }) {
  const t = useT();
  const from = byId.get(line.from);
  const to = byId.get(line.to);
  return (
    <>
      <PanelHead title={`${from?.name ?? line.from} → ${to?.name ?? line.to}`} kind={t(`features.structure.line.${line.kind}` as MessageKey)} onClear={onClear} />
      {ask}
      <div className="flex flex-col gap-3 px-4 py-3">
        {line.kind !== "use" ? (
          <dl className="flex flex-col gap-1">
            <Fact label={t(`features.structure.line.${line.kind}` as MessageKey)} value={t("features.structure.calls", { count: line.count })} />
            {line.distinct > 0 ? <Fact label={t(`features.structure.distinct.${line.kind}` as MessageKey)} value={line.distinct} /> : null}
            {line.kind === "db" && (line.reads || line.writes) ? <Fact label={t("features.structure.rw")} value={`${line.reads ?? 0} · ${line.writes ?? 0}`} /> : null}
          </dl>
        ) : null}
        <div className="flex flex-wrap gap-2">
          {[from, to].map((b) => b ? <Button key={b.id} variant="secondary" size="sm" onClick={() => onBox(b.id)}>{b.name}</Button> : null)}
        </div>
      </div>
    </>
  );
}

function ChangePanel({ loading, changeId, change, marks, byId, onBox }: {
  loading: boolean; changeId: string; change: ReturnType<typeof useChange>["data"]; marks: ReturnType<typeof changeMarks> | null; byId: Map<string, Box>; onBox: (id: string) => void;
}) {
  const t = useT();
  if (loading || !change) {
    return <PanelHead title={t("features.structure.change.loading")}><span role="status" className="h-1 w-full animate-pulse bg-line" /></PanelHead>;
  }
  const groups = marks ? [
    { key: "changed", ids: [...marks.changed] },
    { key: "reached", ids: [...marks.reached] },
  ] : [];
  return (
    <>
      <PanelHead title={t("features.structure.change.title", { repo: change.repo })}>
        <AppLink to={changeHref(changeId)} className={cn("self-start text-xs text-accent hover:underline", focusRing)}>{t("features.structure.change.open")}</AppLink>
      </PanelHead>
      <div className="flex flex-col gap-3 px-4 py-3">
        {change.kind === "start" ? <p className="text-sm text-fg-secondary">{t("features.structure.change.start")}</p> : (
          <dl className="flex flex-col gap-1">
            <Fact label={t("features.structure.change.range")} value={`${shortSha(change.prevCommit)} → ${shortSha(change.commit)}`} />
            <Fact label={t("features.structure.change.commits")} value={change.commitCount} />
            <Fact label={t("features.structure.change.affected")} value={change.affected} />
          </dl>
        )}
        {groups.map((g) => g.ids.length === 0 ? null : (
          <div key={g.key} className="flex flex-col gap-1">
            <h3 className="text-xs font-semibold text-fg-secondary">{t(`features.structure.change.${g.key}` as MessageKey)}</h3>
            <div className="flex flex-wrap gap-2">
              {g.ids.map((id) => <Button key={id} variant="secondary" size="sm" onClick={() => onBox(id)}>{byId.get(id)?.name ?? id}</Button>)}
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

/** 고른 상자·선에 대해 묻기 — 고른 것을 말로 앞에 붙여 답 화면(/answers?q=)에서 묻는다. */
function AskForm({ target }: { target: AskTarget }) {
  const t = useT();
  const navigate = useNavigate();
  const [q, setQ] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!q.trim() || busy) { return; }
    setBusy(true);
    navigate(`/answers?q=${encodeURIComponent(askQuestion(target, q, (k, v) => t(k as MessageKey, v)))}`);
  };
  return (
    <form onSubmit={submit} className="flex flex-col gap-2 border-b border-line px-4 py-3">
      <TextField label={t("features.structure.ask.label")} placeholder={t("features.structure.ask.placeholder")} value={q} onValueChange={({ value }) => setQ(value)} />
      <Button type="submit" variant="primary" size="sm" className="self-end" disabled={!q.trim()} loading={busy}>{t("features.structure.ask.send")}</Button>
    </form>
  );
}
