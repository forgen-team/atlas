/** 변경 기록 화면이 함께 쓰는 코드 표시: 바뀐 줄(-/+), 코드 한 줄, 바뀐 함수, 바깥에서 쓰는 곳, 구성 요소, 쓰던 곳. */
import { useT } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import type { ChangeLine, ChangePart, ChangeReach, ChangeSymbol, ChangeUser } from "./api";
import { pathOf, place, reachHow, viaLabel } from "./format";

/** 줄 번호 칸 하나(이전 또는 지금) */
const NUM = "w-10 shrink-0 select-none text-right text-fg-muted tabular-nums";

/** 코드 줄들: 이전·지금 줄 번호 두 칸 · -/+ · 코드. 건너뛴 자리(gap)에는 ⋯ 한 줄. */
export function CodeLines({ lines, label }: { lines: ChangeLine[]; label?: string }) {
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
export function CodeText({ text }: { text?: string }) {
  if (!text) { return null; }
  return <code className="block min-w-0 overflow-x-auto whitespace-pre bg-canvas-subtle px-2 py-1 font-mono text-xs text-fg">{text}</code>;
}

/** 바뀐 함수·핸들러 하나: 이름 · 종류 · 경로:줄, 그 아래 바뀐 줄(- 이전 / + 지금). */
export function SymbolChange({ s }: { s: ChangeSymbol }) {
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
export function ReachRow({ r }: { r: ChangeReach }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 py-1 text-sm">
      <span className="min-w-0 break-all font-mono text-fg" title={r.file}>{place(r.file, r.line)}</span>
      {r.symbol ? <code className="font-mono text-fg-secondary">{r.symbol}</code> : null}
      <span className="text-fg-muted">{reachHow(r, t)}</span>
    </li>
  );
}

const PART_KIND: Record<ChangePart["kind"], "changes.part.screen" | "changes.part.route" | "changes.part.function" | "changes.part.table"> = {
  screen: "changes.part.screen", route: "changes.part.route", function: "changes.part.function", table: "changes.part.table",
};

/** 구성 요소 하나: 종류 · 이름 · 경로:줄, 그 아래 그 줄의 코드 */
export function PartRow({ p }: { p: ChangePart }) {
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

/** "저장소:경로:줄" — 여러 저장소를 한 화면에서 보므로 저장소까지 */
export const fullPlace = (file: string, line?: number) => (line ? `${file}:${line}` : file);

/**
 * 쓰던 곳 하나: 저장소:경로:줄 · 심볼 · 이어지는 방식(· 아직 씀/이제 안 씀 — mark 일 때), 그 아래 그 줄의 코드와
 * 결과 한 줄(result — 있을 때만).
 */
export function UserRow({ u, result, mark }: { u: ChangeUser; result?: string; mark?: boolean }) {
  const t = useT();
  return (
    <li className="flex min-w-0 flex-col gap-1 py-1">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-sm">
        <span className="min-w-0 break-all font-mono text-fg" title={u.file}>{fullPlace(u.file, u.line)}</span>
        {u.symbol ? <code className="font-mono text-fg-secondary">{u.symbol}</code> : null}
        <span className="text-fg-muted">{viaLabel(u.via, t)}</span>
        {mark ? (u.still ? <span className="text-danger">{t("changes.user.still")}</span> : <span className="text-fg-muted">{t("changes.user.gone")}</span>) : null}
      </div>
      <CodeText text={u.text} />
      {result ? <p className="text-sm text-danger">{result}</p> : null}
    </li>
  );
}
