/** 주 노트의 LLM 서술 표시: 근거 칩(파일:줄), 그 주 요약 문장들, 항목 하나의 「바뀌기 전 / 바뀐 뒤 / 할 일」. */
import { useState } from "react";
import { Sheet } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { CodePath } from "@/src/shared/ui/CodePath";
import { CodeQuote } from "@/src/shared/ui/CodeQuote";
import type { Story, StoryItem, StoryLine, StoryRef } from "./api";
import { refLabels, refTitle } from "./format";

/** 서술 문장: `식별자` 는 코드 글꼴로, 나머지는 글 그대로 */
export function Prose({ text }: { text: string }) {
  const parts = text.split(/`([^`\n]+)`/);
  return (
    <>
      {parts.map((p, i) => (i % 2 === 1
        ? <code key={i} className="font-mono text-fg">{p}</code>
        : p))}
    </>
  );
}

/** 근거 칩: 「변경 영향」 답의 근거 칩(ask/TurnView EvidenceChip)과 같은 크기. 눌리지 않는 칩도 같은 높이로 한 줄에 맞춘다 */
const CHIP = "inline-flex h-6 max-w-full items-center border px-2 align-middle font-mono text-xs";

/** 근거 칩들: 문장 끝 작은 「파일:줄」. 서술을 쓸 때 본 코드가 있으면 눌러 오른쪽 서랍에서 그 코드를 본다 */
export function RefChips({ refs }: { refs: StoryRef[] | null | undefined }) {
  const t = useT();
  const [open, setOpen] = useState<{ ref: StoryRef; label: string } | null>(null);
  const list = refs ?? [];
  if (list.length === 0) { return null; }
  return (
    <span role="list" aria-label={t("changes.story.refs")} className="ml-1 inline-flex flex-wrap gap-1 align-baseline">
      {refLabels(list).map(({ ref, label }) => (
        <span key={refTitle(ref)} role="listitem" className="inline-flex min-w-0 max-w-full">
          {ref.quote ? (
            <button type="button" title={refTitle(ref)} aria-expanded={open?.ref === ref} aria-label={t("changes.story.ref_open", { ref: label })}
              onClick={() => setOpen((v) => (v?.ref === ref ? null : { ref, label }))}
              className={cn(CHIP, focusRing, open?.ref === ref ? "border-accent bg-accent-subtle text-accent-text" : "border-line text-fg-secondary hover:bg-canvas-hover")}>
              <span className="truncate">{label}</span>
            </button>
          ) : (
            <code title={refTitle(ref)} className={cn(CHIP, "border-line-subtle bg-canvas-subtle text-fg-muted")}><span className="truncate">{label}</span></code>
          )}
        </span>
      ))}
      {open?.ref.quote ? (
        <Sheet open desktop="side" onOpenChange={(v) => { if (!v) { setOpen(null); } }} title={open.label}
          description={<>{open.ref.role ? <span className="block">{open.ref.role}</span> : null}<CodePath text={refTitle(open.ref)} /></>}>
          <CodeQuote text={open.ref.quote} className="border border-line-subtle bg-canvas-subtle" />
        </Sheet>
      ) : null}
    </span>
  );
}

/** 「이전 수집 기준」 — 지금 사실과 다른 때 쓴 서술. 주 요약에 한 번만 붙인다 */
export function StaleMark({ stale }: { stale?: boolean }) {
  const t = useT();
  if (!stale) { return null; }
  return <span className="ml-2 text-xs text-warning">{t("changes.story.stale")}</span>;
}

/** 그 주 요약: 문장마다 한 줄 + 근거 칩 */
export function StorySummary({ lines, stale }: { lines: StoryLine[]; stale?: boolean }) {
  const t = useT();
  if (lines.length === 0) { return stale ? <p className="text-sm"><StaleMark stale /></p> : null; }
  return (
    <div aria-label={t("changes.story.summary")} role="group" className="flex min-w-0 flex-col gap-1 text-sm leading-6 text-fg">
      {lines.map((l, i) => (
        <p key={i} className="min-w-0 break-words">
          <Prose text={l.text} />
          <RefChips refs={l.refs} />
          {i === 0 ? <StaleMark stale={stale} /> : null}
        </p>
      ))}
    </div>
  );
}

const ITEM_ROWS = [
  ["now", "changes.story.now"],
  ["then", "changes.story.then"],
  ["todo", "changes.story.todo"],
] as const;

const LABEL = "grid text-fg-muted before:invisible before:col-start-1 before:row-start-1 before:content-[attr(data-a)] after:invisible after:col-start-1 after:row-start-1 after:content-[attr(data-b)]";

/** 서술이 있으면 그 서술, 한도 때문에 다음 수집으로 넘긴 항목이면 「서술 준비 중」, 그 밖(서술 대상이 아니거나 근거가 모자라 못 쓴 항목)은 아무것도 */
export function ItemStory({ story, itemKey }: { story?: Story | null; itemKey: string }) {
  const t = useT();
  const item = story?.items?.[itemKey];
  if (item) { return <StoryItemLines item={item} />; }
  if (story?.waiting?.includes(itemKey)) {
    return <p className="text-xs text-fg-muted">{t("changes.story.pending")}</p>;
  }
  return null;
}

/** 항목 하나의 서술: 맨 위 한 줄 제목(무엇이 왜 바뀌었나), 그 아래 「바뀌기 전 / 바뀐 뒤 / 할 일」 중 있는 것만. 근거 칩은 마지막 줄 끝 */
export function StoryItemLines({ item }: { item?: StoryItem }) {
  const t = useT();
  if (!item) { return null; }
  const rows = ITEM_ROWS.filter(([k]) => item[k]);
  if (!item.title && rows.length === 0 && !item.same) { return null; }
  const chips = <RefChips refs={item.refs} />;
  return (
    <div className="flex min-w-0 flex-col gap-1">
      {item.title ? (
        <p className="min-w-0 break-words text-sm font-medium text-fg">
          <Prose text={item.title} />
          {rows.length === 0 && !item.same ? chips : null}
        </p>
      ) : null}
      {item.same ? (
        <p className="min-w-0 break-words text-sm text-fg-muted">
          {t("changes.story.same", { name: item.sameName || item.same })}
          {rows.length === 0 ? chips : null}
        </p>
      ) : null}
      {rows.length > 0 ? (
        <dl className="grid min-w-0 grid-cols-[max-content_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm">
          {rows.map(([k, label], i) => (
            <div key={k} className="contents">
              {/* 다른 두 라벨을 보이지 않게 같은 칸에 겹친다(글자가 아니라 CSS 값) — 라벨 칸 폭이 항목마다 같아 본문 시작이 맞는다 */}
              <dt
                data-a={t(ITEM_ROWS.filter(([o]) => o !== k)[0]![1])}
                data-b={t(ITEM_ROWS.filter(([o]) => o !== k)[1]![1])}
                className={LABEL}
              >
                <span className="col-start-1 row-start-1">{t(label)}</span>
              </dt>
              <dd className="min-w-0 break-words text-fg-secondary">
                <Prose text={item[k] ?? ""} />
                {i === rows.length - 1 ? chips : null}
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
    </div>
  );
}
