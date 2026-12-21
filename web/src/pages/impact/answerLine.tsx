import { InlineText } from "@/src/pages/ask/TurnView";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import { CodeQuote } from "@/src/shared/ui/CodeQuote";
import type { AnswerSection, AnswerSentence, AskAnswer, FlowLayer } from "./api";

/** 문장 종류의 앞말. 색으로 꾸미지 않는다(강조색은 고른 줄·영역끼리 이어짐 선만, 초록·노랑은 상태 뜻에만 — policy/10 §1). */
export const KINDS: Partial<Record<AnswerSection, { label: MessageKey }>> = {
  decide: { label: "impact.flow.kind.decide" },
  risk: { label: "impact.flow.kind.risk" },
  impact: { label: "impact.flow.kind.impact" },
  test: { label: "impact.flow.kind.test" },
};

export const LAYER_NAME: Record<FlowLayer, MessageKey> = { ui: "impact.flow.layer.ui", srv: "impact.flow.layer.srv", data: "impact.flow.layer.data" };

/** 문장 하나와 답 안 번호(펼침 상태의 열쇠). */
export interface Line { i: number; x: AnswerSentence }

/** 줄에 쓰는 요약: AI 가 쓴 headline, 없으면(옛 답) 원문. 자르기는 글자 수가 아니라 화면 폭으로 한다. */
export function headOf(x: AnswerSentence): string {
  const own = x.headline?.trim();
  if (own) { return own; }
  return x.text.replace(/`/g, "").replace(/\*\*/g, "").replace(/\s+/g, " ").trim();
}

/** 근거 등급: ●확인(코드로 이어짐) / ○추정. */
export function Grade({ grade }: { grade: string }) {
  const t = useT();
  const sure = grade === "code";
  return <span className="whitespace-nowrap">{sure ? "●" : "○"}{t(sure ? "impact.flow.grade.code" : "impact.flow.grade.inferred")}</span>;
}

/** 코드 경로를 자르지 않고 `/` 뒤에서만 줄을 바꾼다(<wbr>) — 그래도 안 들어가는 한 낱말만 글자 사이에서(break-words). */
export function CodePath({ path, className }: { path: string; className?: string }) {
  const parts = path.split(/(?<=[/#])/);
  return <span className={className ?? "min-w-0 break-words text-xs text-fg-muted"}>{parts.flatMap((part, i) => (i === 0 ? [part] : [<wbr key={i} />, part]))}</span>;
}

/** 근거 라벨 `저장소/경로#심볼` 의 짧은 이름: 심볼, 없으면 파일 이름. */
export function refShort(full: string): string {
  const hash = full.lastIndexOf("#");
  return hash >= 0 ? full.slice(hash + 1) : full.split("/").pop() || full;
}

/**
 * 줄 번호가 앞에 붙은 코드(`138\t코드`): 번호는 제 칸에, 접힌 줄은 코드 칸 안에서 이어진다(번호 아래로 내려가 새 줄처럼 읽히지 않게).
 * 근거가 가리킨 줄(at)은 굵은 번호로 짚는다.
 */
function NumberedLines({ code, at }: { code: string; at?: number }) {
  return code.replace(/\n$/, "").split("\n").map((line, i) => {
    const [, no, text] = /^(\d+)\t(.*)$/.exec(line) ?? [];
    const here = no !== undefined && Number(no) === at;
    return (
      <span key={i} data-line={here ? "here" : undefined} className="flex gap-2">
        <span className={cn("w-10 shrink-0 select-none text-right tabular-nums", here ? "font-semibold text-fg" : "text-fg-muted")}>{no}</span>
        <span className="min-w-0 flex-1 break-words">{(no === undefined ? line : text) || " "}</span>
      </span>
    );
  });
}

const CHANGE_PARTS = [
  { key: "now", label: "impact.change.now" },
  { key: "then", label: "impact.change.then" },
  { key: "todo", label: "impact.change.todo" },
] as const;

/** 펼친 줄의 원문, 그 자리의 지금 → 바꾼 뒤 → 할 일, 근거와 그 코드 줄(그 자리에서). 근거 경로는 자르지 않는다. */
export function Detail({ x, answer }: { x: AnswerSentence; answer: AskAnswer }) {
  const t = useT();
  const refs = answer.evidence.filter((e) => x.refs.includes(e.n));
  const parts = CHANGE_PARTS.flatMap((p) => { const text = x.change?.[p.key]; return text ? [{ ...p, text }] : []; });
  return (
    <div className="flex min-w-0 flex-col gap-1 border-l-2 border-line-subtle py-1 pl-2">
      <p className="break-words text-sm leading-6 text-fg [&_code]:break-keep"><InlineText text={x.text} /></p>
      {parts.length > 0 ? (
        <dl className="grid min-w-0 grid-cols-[4rem_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm leading-6">
          {parts.map((p) => (
            <div key={p.key} className="contents">
              <dt className="text-fg-secondary">{t(p.label)}</dt>
              <dd className="min-w-0 break-words text-fg [&_code]:break-keep"><InlineText text={p.text} /></dd>
            </div>
          ))}
        </dl>
      ) : null}
      {refs.length > 0 ? (
        <ol className="flex min-w-0 flex-col gap-1 text-xs text-fg-secondary">
          {refs.map((e) => {
            const full = e.label || e.node;
            const short = refShort(full);
            return (
              <li key={e.n} className="flex min-w-0 items-baseline gap-2">
                <span className="shrink-0 tabular-nums">[{e.n}]</span>
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="break-words text-fg">{short}</span>
                  {short !== full ? <CodePath path={e.line ? `${full}:${e.line}` : full} /> : null}
                  {e.code ? <div className="mt-1"><CodeQuote text={e.code} className="bg-canvas-subtle"><NumberedLines code={e.code} at={e.line} /></CodeQuote></div> : null}
                </span>
              </li>
            );
          })}
        </ol>
      ) : null}
    </div>
  );
}
