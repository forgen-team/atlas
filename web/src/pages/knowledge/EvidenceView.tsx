import type { ReactNode } from "react";
import { Sheet, useIsSplit } from "@forgen-team/ui";
import type { ClaimEvidence, Evidence, Verification } from "@/src/shared/api/knowledge";
import { evidenceKindLabel } from "@/src/shared/lib/knowledge-labels";
import { t, useT, type MessageKey } from "@/src/shared/i18n";
import { CodeQuote } from "@/src/shared/ui/CodeQuote";

const STATE_LABELS: Record<Evidence["state"], MessageKey | null> = { live: null, moved: "knowledge.ev.moved", changed: "knowledge.ev.changed", orphaned: "knowledge.ev.orphaned" };

/** 코드 줄 범위: 시작과 끝이 같으면 `69`, 다르면 `3-5`. */
function lineRange(l: Evidence["locator"]): string {
  const start = l.startLine ?? "";
  return l.endLine != null && l.endLine !== l.startLine ? `${start}-${l.endLine}` : `${start}`;
}

/** 사람이 열 수 있는 위치 이름: 코드는 repo/path:줄@커밋, 그 밖은 티켓 키·PR·문서 제목. */
export function locationLabel(ev: Evidence): string {
  const l = ev.locator;
  if (ev.kind === "code_span") {
    const commit = l.commit ? `@${l.commit.slice(0, 7)}` : "";
    return `${l.repo ?? ""}/${l.path ?? ""}:${lineRange(l)}${commit}`;
  }
  if (l.issueKey) { return l.issueKey; }
  if (l.prNumber) { return `PR #${l.prNumber}`; }
  if (l.heading) { return `${l.docId ?? t("knowledge.ev.doc")} › ${l.heading}`; }
  return l.docId ?? (l.channel ? `#${l.channel}` : (l.url ?? evidenceKindLabel(ev.kind)));
}

/** 근거 칩의 짧은 이름: 코드는 `파일명:줄`(저장소·경로·커밋은 locationLabel 툴팁), 그 밖은 locationLabel. */
export function chipLabel(ev: Evidence): string {
  if (ev.kind !== "code_span") { return locationLabel(ev); }
  const path = ev.locator.path ?? "";
  return `${path.slice(path.lastIndexOf("/") + 1)}:${lineRange(ev.locator)}`;
}

/** 인용문 안의 맞은 리터럴을 <mark> 로 강조한다(대소문자 그대로). */
export function highlight(quote: string, verify: Verification): ReactNode[] {
  const terms = (verify.literals ?? []).filter((l) => l.found)
    .flatMap((l) => [l.text, l.norm])
    .filter((t, i, all) => t.length > 0 && quote.includes(t) && all.indexOf(t) === i)
    .sort((a, b) => b.length - a.length);
  if (terms.length === 0) { return [quote]; }
  const pattern = new RegExp(`(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`, "g");
  return quote.split(pattern).map((part, i) => (terms.includes(part) ? <mark key={i} className=" bg-success-subtle text-fg">{part}</mark> : part));
}

/**
 * 대조에서 「다른 숫자」로 보일 것: 원문 줄 머리의 줄 번호(`83: …`)와 근거 위치의 줄 범위(시작·끝 줄)에서 나온 숫자는 뺀다 —
 * 코드 값이 아니라 위치라 답 문장과 견줄 것이 아니다.
 */
export function otherNumbers(verify: Verification, ev: Evidence): string[] {
  const lineNos = new Set<string>();
  for (const m of ev.quote.matchAll(/^\s*(\d+)[:|]/gm)) { lineNos.add(String(Number(m[1]))); }
  for (const n of [ev.locator.startLine, ev.locator.endLine]) { if (n != null) { lineNos.add(String(n)); } }
  return (verify.otherNumbers ?? []).filter((n) => !lineNos.has(n.replace(/,/g, "")));
}

function LiteralChecks({ verify, ev }: { verify: Verification; ev: Evidence }) {
  const t = useT();
  const matched = verify.matched ?? [];
  const missing = verify.missing ?? [];
  const others = otherNumbers(verify, ev);
  if (matched.length + missing.length + others.length === 0) {
    return <p className="text-xs text-fg-muted">{t("knowledge.ev.no_literals")}</p>;
  }
  return (
    <ul aria-label={t("knowledge.ev.literals")} className="flex flex-wrap gap-1 text-xs">
      {matched.map((m) => <li key={`m-${m}`} className=" bg-success-subtle px-2 py-1 text-success">✓ {m}</li>)}
      {missing.map((m) => <li key={`x-${m}`} className=" bg-danger-subtle px-2 py-1 text-danger">{t("knowledge.ev.missing", { value: m })}</li>)}
      {others.length > 0 ? <li className=" bg-warning-subtle px-2 py-1 text-warning">{t("knowledge.ev.other_numbers", { list: others.join(", ") })}</li> : null}
    </ul>
  );
}

/** 근거 하나: 종류 · 위치(링크가 있으면 새 탭) · 원문 인용 · 리터럴 대조 결과(대조가 없는 근거 — 여정 단계의 코드 — 는 원문까지). */
export function EvidenceView({ item, index }: { item: Pick<ClaimEvidence, "evidence"> & { verify?: Verification }; index: number }) {
  const t = useT();
  const { evidence: ev, verify } = item;
  const label = locationLabel(ev);
  const state = STATE_LABELS[ev.state] ? t(STATE_LABELS[ev.state]!) : null;
  return (
    <li className="flex flex-col gap-2 border border-line-subtle bg-canvas-subtle p-2">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-secondary">
        <span className="font-medium text-fg">E{index + 1} {evidenceKindLabel(ev.kind)}</span>
        {ev.locator.url ? (
          <a href={ev.locator.url} target="_blank" rel="noreferrer" className="break-all text-accent-text underline-offset-2 hover:underline">{label}</a>
        ) : <code className="break-all">{label}</code>}
        {state ? <span className="text-warning">{state}</span> : null}
      </div>
      <CodeQuote text={ev.quote} className="bg-canvas">{verify ? highlight(ev.quote, verify) : ev.quote}</CodeQuote>
      {verify ? <LiteralChecks verify={verify} ev={ev} /> : null}
    </li>
  );
}

/**
 * 근거 칩을 눌러 연 원문 — 데스크톱(≥1024)은 칩 아래 제자리 펼침, 폰은 하단 Sheet(원문 12줄 코드·대조 결과는 팝오버에 담기엔 길고,
 * 폰 폭에서 제자리로 펴면 주장·판정을 밀어낸다). 지식 카드·묻기·여정 근거가 같이 쓴다.
 */
export function EvidenceOpen({ item, index, onClose, className }: {
  item: Pick<ClaimEvidence, "evidence"> & { verify?: Verification };
  index: number;
  onClose: () => void;
  className?: string;
}) {
  const t = useT();
  const split = useIsSplit();
  const body = <ul className={split ? className : undefined}><EvidenceView item={item} index={index} /></ul>;
  if (split) { return body; }
  return (
    <Sheet open onOpenChange={(open) => { if (!open) { onClose(); } }} title={t("knowledge.ev.title", { number: index + 1 })}>
      {body}
    </Sheet>
  );
}
