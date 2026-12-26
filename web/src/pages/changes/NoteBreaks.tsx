/** 주 노트의 계약 변경 구역: ① 놓친 곳(+ 확인 못 함) · ⑤ 함께 고쳐진 계약 변경(접힘). */
import { Badge, Disclosure } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { useWidth } from "@/src/shared/lib/useWidth";
import type { NoteBreak, Story } from "./api";
import { CodeLines, UserRow } from "./code";
import { breakLabel, userResult } from "./format";
import { ItemStory } from "./story";

export const H3 = "text-base font-medium text-fg";
export const H4 = "text-sm font-medium text-fg-secondary";
const COUNT = "ml-2 text-sm font-normal text-fg-muted tabular-nums";

/** 제목 줄: 저장소 배지 · 종류·바뀜 · 이름(→ 새 이름) */
function BreakTitle({ b }: { b: NoteBreak }) {
  const t = useT();
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
      <Badge tone="neutral" variant="weak">{b.repo}</Badge>
      <span className="shrink-0 text-fg-secondary">{breakLabel(b, t)}</span>
      <code className="min-w-0 break-all font-mono text-fg">{b.to ? `${b.name} → ${b.to}` : b.name}</code>
    </div>
  );
}

/** 놓친 곳 카드 하나: 제목 줄, 서술(바뀌기 전 / 바뀐 뒤 / 할 일), 아직 쓰는 곳(코드 줄·결과), 접힌 「바뀐 코드」 */
function MissedCard({ b, story }: { b: NoteBreak; story?: Story | null }) {
  const t = useT();
  const still = (b.users ?? []).filter((u) => u.still);
  const total = b.still ?? still.length;
  const code = [...(b.was ?? []), ...(b.is ?? [])];
  return (
    <li className="flex min-w-0 flex-col gap-2 border border-line bg-canvas-elevated p-3">
      <BreakTitle b={b} />
      <ItemStory story={story} itemKey={b.key} />
      <div className="flex min-w-0 flex-col">
        <h4 className={H4}>{t("changes.note.still_users", { count: total })}</h4>
        <ul className="flex min-w-0 flex-col">
          {still.map((u) => <UserRow key={`${u.file}#${u.line ?? 0}`} u={u} result={userResult(b, u, t)} />)}
        </ul>
        {total > still.length ? <span className="text-xs text-fg-muted">{t("changes.reach.more", { count: total - still.length })}</span> : null}
      </div>
      {code.length > 0 ? (
        <Disclosure title={t("changes.note.code")}>
          <CodeLines lines={code} label={t("changes.note.code")} />
          {b.wasMore ? <span className="text-xs text-fg-muted">{t("changes.lines.more", { count: b.wasMore })}</span> : null}
        </Disclosure>
      ) : null}
    </li>
  );
}

/** ① 놓친 곳: 계약이 바뀌었는데 지금 최신 코드가 아직 옛것을 쓰는 곳, 아래에 확인 못 한 것. 둘 다 없으면 「놓친 곳 없음」 한 줄. */
export function MissedSection({ missed, unchecked, settled, story }: { missed: NoteBreak[]; unchecked: NoteBreak[]; settled: NoteBreak[]; story?: Story | null }) {
  const t = useT();
  const title = t("changes.note.missed");
  const together = settled.filter((b) => usersOf(b) > 0).length;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h3 className={H3}>{title}<span className={COUNT}>{missed.length}</span></h3>
      {missed.length + unchecked.length === 0 ? (
        <div className="flex flex-col gap-1 text-sm">
          <p className="text-fg-secondary">{t("changes.note.missed_none")}</p>
          {together > 0 ? <p className="text-fg-muted">{t("changes.note.settled_all", { count: together })}</p> : null}
        </div>
      ) : null}
      {missed.length > 0 ? (
        <ul aria-label={title} className="flex min-w-0 flex-col gap-3">{missed.map((b) => <MissedCard key={b.key} b={b} story={story} />)}</ul>
      ) : null}
      {unchecked.length > 0 ? (
        <div className="flex min-w-0 flex-col gap-1 pt-1">
          <h4 className={H4}>{t("changes.note.unchecked")}<span className={COUNT}>{unchecked.length}</span></h4>
          <ul aria-label={t("changes.note.unchecked")} className="flex min-w-0 flex-col divide-y divide-line-subtle">
            {unchecked.map((b) => (
              <li key={b.key} className="flex min-w-0 flex-col gap-1 py-2">
                <BreakTitle b={b} />
                <p className="text-sm text-fg-muted">{t("changes.note.unchecked_why")}</p>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}

/** 계약 변경이 쓰던 곳 수(보인 것 + 나머지) */
export function usersOf(b: NoteBreak): number { return (b.users ?? []).length + (b.moreUsers ?? 0); }

/**
 * ⑤ 계약은 바뀌었지만 지금 옛것을 쓰는 곳이 없는 변경(접힘). 쓰던 곳을 함께 고친 것과
 * 처음부터 쓰던 곳이 없던 것을 나눈다 — 한데 섞으면 「함께 고침」이 쓰던 곳 없는 것까지 말하게 된다.
 */
export function SettledSection({ settled }: { settled: NoteBreak[] }) {
  const together = settled.filter((b) => usersOf(b) > 0);
  const unused = settled.filter((b) => usersOf(b) === 0);
  return (
    <>
      <SettledList list={together} titleKey="changes.note.settled" />
      <SettledList list={unused} titleKey="changes.note.unused" />
    </>
  );
}

/** 칸을 맞춘 격자로 둘 수 있는 최소 폭(px) — 이보다 좁으면 이름 칸이 몇 글자로 짓눌려 줄 안에 쌓는다 */
const SETTLED_GRID_MIN = 720;

function SettledList({ list, titleKey }: { list: NoteBreak[]; titleKey: "changes.note.settled" | "changes.note.unused" }) {
  const t = useT();
  const [ref, width] = useWidth<HTMLElement>();
  if (list.length === 0) { return null; }
  const title = t(titleKey);
  const grid = width === 0 || width >= SETTLED_GRID_MIN;
  const users = (b: NoteBreak) => {
    const n = usersOf(b);
    return n > 0 ? t("changes.note.settled_users", { count: n }) : null;
  };
  return (
    <section ref={ref} aria-label={title} className="flex min-w-0 flex-col">
      <Disclosure title={title} meta={list.length}>
        {grid ? (
          // 줄마다 같은 칸(저장소 | 종류 | 이름 | 쓰던 곳)이 같은 x 에 오게 한 격자
          <ul aria-label={title} className="grid min-w-0 grid-cols-[max-content_max-content_minmax(0,max-content)_minmax(max-content,1fr)] gap-x-3 text-sm">
            {list.map((b) => (
              <li key={b.key} className="col-span-4 grid grid-cols-subgrid items-center border-b border-line-subtle py-2 last:border-b-0">
                <span className="min-w-0"><Badge tone="neutral" variant="weak">{b.repo}</Badge></span>
                <span className="text-fg-secondary">{breakLabel(b, t)}</span>
                <code className="min-w-0 break-all font-mono text-fg">{b.to ? `${b.name} → ${b.to}` : b.name}</code>
                <span className="text-fg-muted">{users(b)}</span>
              </li>
            ))}
          </ul>
        ) : (
          <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
            {list.map((b) => (
              <li key={b.key} className="flex min-w-0 flex-col gap-1 py-2">
                <BreakTitle b={b} />
                {users(b) ? <span className="text-sm text-fg-muted">{users(b)}</span> : null}
              </li>
            ))}
          </ul>
        )}
      </Disclosure>
    </section>
  );
}
