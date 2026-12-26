import { useEffect, useMemo, useState } from "react";
import { CommandPalette, commandHotkeyLabel, useUI, type CommandItem, type CommandSection } from "@forgen-team/ui";
import { featureHref, useFeatures, type Feature } from "@/src/pages/features/api";
import { useCards } from "@/src/shared/api/cards";
import { cardHeadline, type Card } from "@/src/shared/api/knowledge";
import { useT } from "@/src/shared/i18n";
import { KIND_LABELS } from "@/src/shared/lib/knowledge-labels";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";

/** 검색어를 이만큼 멈춘 뒤 서버에 묻는다(지식 › 전체 검색과 같은 쪽 감각). */
const SEARCH_DELAY_MS = 200;
/** 한 구역에 보일 결과 수 */
const SECTION_LIMIT = 8;

/** 키트 AppFrame ⌘K 버튼과 같은 그림 */
const SearchIcon = (
  <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.8">
    <circle cx="11" cy="11" r="6.5" />
    <path d="M16 16l4.5 4.5" />
  </svg>
);

function useDebounced(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), SEARCH_DELAY_MS);
    return () => clearTimeout(timer);
  }, [value]);
  return settled;
}

/** 키트 filterCommands 와 같은 규칙: 모든 낱말이 들어 있어야 한다(대소문자 무시). */
const matchesAll = (text: string, query: string) => {
  const hay = text.toLowerCase();
  return query.toLowerCase().split(/\s+/).filter(Boolean).every((w) => hay.includes(w));
};

/** 서버 GET …/cards?q= 는 한 덩이 부분일치라 "delete role" 이 0건이다 — 가장 긴 낱말 하나로 묻고 나머지 낱말은 matchesAll 로 거른다. */
const serverWord = (query: string) => query.split(/\s+/).filter(Boolean).reduce((a, b) => (b.length > a.length ? b : a), "");

const cardText = (card: Card) => [card.title, card.summary, card.headline].filter(Boolean).join(" ");

const featureText = (f: Feature) => [f.name, f.line, f.areaName, ...(f.words ?? []), ...(f.aliases ?? []), ...(f.terms ?? [])].filter(Boolean).join(" ");

/**
 * ⌘K 검색 결과 구역(QA-12, 시안 v2): 명령 아래에 지금 작업 공간의 기능(이름·한 줄·영역·낱말, 명령에 이미 있는 기능은 빼고)과
 * 규칙·용어 카드(이미 있는 GET …/cards?q=, 낱말 AND — 그 카드가 든 기능 페이지로)를 붙인다. 검색어가 비면 아무것도 묻지 않는다.
 */
function useSearchSections(query: string, open: boolean, shown: Set<string>): { sections: CommandSection[]; busy: boolean } {
  const tr = useT();
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const term = useDebounced(query.trim());
  const searching = open && term.length > 0;
  const cards = useCards(searching ? ws : null, { q: serverWord(term) });
  const features = useFeatures(open ? ws : null).data?.features;
  const sections = useMemo(() => {
    if (!searching) { return []; }
    const all = features ?? [];
    // 명령의 distinctFeatures 와 같은 규칙: 이름·영역이 같은 기능은 한 번만(명령에 이미 있으면 검색 구역에서 다시 내지 않는다)
    const pair = (f: Feature) => `${f.name}\u0000${f.areaName ?? ""}`;
    const seen = new Set(all.filter((f) => shown.has(`feature:${f.id}`)).map((f) => pair(f)));
    const featureItems: CommandItem[] = all.filter((f) => {
      if (shown.has(`feature:${f.id}`) || seen.has(pair(f)) || !matchesAll(featureText(f), term)) { return false; }
      seen.add(pair(f));
      return true;
    }).slice(0, SECTION_LIMIT).map((f) => ({ id: `feature:${f.id}`, label: f.name, description: f.areaName, href: featureHref(f.id) }));
    const owner = (card: Card) => all.find((f) => (f.cards ?? []).includes(card.id));
    const cardItems: CommandItem[] = (cards.data ?? []).filter((card) => matchesAll(cardText(card), term))
      .flatMap((card) => {
        const f = owner(card);
        return f ? [{ id: `card:${card.id}`, label: cardHeadline(card), description: [KIND_LABELS[card.kind], f.name].join(" · "), href: featureHref(f.id) }] : [];
      })
      .slice(0, SECTION_LIMIT);
    return [
      { key: "features", label: tr("witems.cmd.group_features"), items: featureItems },
      { key: "rules", label: tr("witems.cmd.group_rules"), items: cardItems },
    ];
  }, [searching, cards.data, features, shown, term, tr]);
  return { sections, busy: searching && cards.isFetching };
}

/**
 * 단독판 상단 바 ⌘K(AppFrame 의 버튼과 같은 모양·이름) + 명령 팔레트. AppFrame 팔레트는 검색어·결과 구역을 받지 않아
 * 앱이 직접 건다 — 명령은 그대로 키트 규칙으로 거르고, 그 아래 기능·규칙 결과를 붙인다(QA-12).
 */
export function AppPalette({ commands }: { commands: CommandItem[] }) {
  const tr = useT();
  const { messages } = useUI();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const shown = useMemo(() => new Set(commands.map((c) => c.id)), [commands]);
  const { sections, busy } = useSearchSections(query, open, shown);
  const hotkey = commandHotkeyLabel();
  function onOpenChange(next: boolean) {
    setOpen(next);
    if (!next) { setQuery(""); }
  }
  return (
    <>
      <button type="button" className="fg-frame__cmdk fg-control" aria-haspopup="dialog" aria-expanded={open}
        aria-keyshortcuts="Meta+K Control+K" aria-label={messages.commandsButton(hotkey)} onClick={() => onOpenChange(true)}>
        {SearchIcon}
        <span className="fg-frame__cmdk-text">{messages.commands}</span>
        <kbd className="fg-frame__kbd">{hotkey}</kbd>
      </button>
      <CommandPalette commands={commands} open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery}
        sections={sections} busy={busy} emptyText={busy ? tr("witems.cmd.searching") : undefined} />
    </>
  );
}
