/** 주 노트의 기능 구역: ② 새 기능 · ③ 바뀐 기능 · ④ 없어진 기능(+ 이름 바뀜). 항목 하나 = 기능 하나(저장소 여럿을 함께 본다). */
import { useState } from "react";
import { Badge, Button, Disclosure } from "@forgen-team/ui";
import { featureHref } from "@/src/pages/features/api";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import type { NoteFeature, NoteFeaturePart, NoteRenamed, Story } from "./api";
import { PartRow, ReachRow, SymbolChange, UserRow } from "./code";
import { H3, H4 } from "./NoteBreaks";
import { ItemStory } from "./story";

/** 구역마다 처음 보이는 기능 수 — 나머지는 「n개 더 보기」 */
const SHOWN = 10;
const LINK = cn("inline-flex min-h-touch items-center text-sm font-medium text-accent-text underline-offset-2 hover:underline", focusRing);
const COUNT = "ml-2 text-sm font-normal text-fg-muted tabular-nums";

/** 저장소 하나의 바뀐 코드: 바뀐 함수 · 바깥에서 쓰는 곳 · 구성 요소 · 쓰던 곳 */
function PartDetail({ p, several }: { p: NoteFeaturePart; several: boolean }) {
  const t = useT();
  const symbols = p.symbols ?? [];
  const reaches = p.reaches ?? [];
  const parts = p.parts ?? [];
  const users = p.users ?? [];
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {several ? <h4 className={H4}>{p.repo}</h4> : null}
      {symbols.length > 0 ? <ul className="flex min-w-0 flex-col gap-3">{symbols.map((s) => <SymbolChange key={`${s.file}#${s.name}#${s.line ?? 0}`} s={s} />)}</ul> : null}
      {p.moreSymbols ? <span className="text-xs text-fg-muted">{t("changes.symbol.more", { count: p.moreSymbols })}</span> : null}
      {reaches.length > 0 ? (
        <div className="flex min-w-0 flex-col">
          <h5 className="text-sm text-fg-secondary">{t("changes.reach.title")}</h5>
          <ul className="flex min-w-0 flex-col">{reaches.map((r) => <ReachRow key={`${r.file}#${r.symbol ?? ""}#${r.line ?? 0}`} r={r} />)}</ul>
          {p.moreReaches ? <span className="text-xs text-fg-muted">{t("changes.reach.more", { count: p.moreReaches })}</span> : null}
        </div>
      ) : null}
      {parts.length > 0 ? (
        <div className="flex min-w-0 flex-col">
          <h5 className="text-sm text-fg-secondary">{t("changes.parts.title", { count: parts.length + (p.moreParts ?? 0) })}</h5>
          <ul className="flex min-w-0 flex-col">{parts.map((x) => <PartRow key={`${x.kind}#${x.name}#${x.file}#${x.line ?? 0}`} p={x} />)}</ul>
        </div>
      ) : null}
      {users.length > 0 ? (
        <div className="flex min-w-0 flex-col">
          <h5 className="text-sm text-fg-secondary">{t("changes.note.users", { count: users.length + (p.moreUsers ?? 0) })}</h5>
          <ul className="flex min-w-0 flex-col">{users.map((u) => <UserRow key={`${u.file}#${u.line ?? 0}`} u={u} mark />)}</ul>
        </div>
      ) : null}
    </div>
  );
}

const hasDetail = (p: NoteFeaturePart) =>
  [p.symbols, p.reaches, p.parts, p.users].some((l) => (l ?? []).length > 0) || Boolean(p.moreSymbols);

/** 기능 하나: 이름(기능 페이지, 없어진 기능은 글자만) · 저장소 배지들, 서술, 접힌 「바뀐 코드」 */
function FeatureItem({ f, story, link }: { f: NoteFeature; story?: Story | null; link: boolean }) {
  const t = useT();
  const repos = f.repos ?? [];
  const shown = repos.filter((p) => hasDetail(p));
  return (
    <li className="flex min-w-0 flex-col gap-1 py-2">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        {link ? <AppLink to={featureHref(f.id)} className={LINK}>{f.name}</AppLink> : <span className="min-h-touch content-center text-sm font-medium text-fg">{f.name}</span>}
        {repos.map((p) => <Badge key={p.repo} tone="neutral" variant="weak">{p.repo}</Badge>)}
      </div>
      <ItemStory story={story} itemKey={f.key} />
      {shown.length > 0 ? (
        <Disclosure title={t("changes.note.code")}>
          <div className="flex min-w-0 flex-col gap-4 pb-2">{shown.map((p) => <PartDetail key={p.repo} p={p} several={shown.length > 1} />)}</div>
        </Disclosure>
      ) : null}
    </li>
  );
}

/** 기능 구역 하나 — 비어 있으면(이름 바뀜도 없으면) 제목째 뺀다 */
function FeatureSection({ titleKey, list, story, link, renamed }: {
  titleKey: MessageKey; list: NoteFeature[]; story?: Story | null; link: boolean; renamed?: NoteRenamed[];
}) {
  const t = useT();
  const [all, setAll] = useState(false);
  const moved = renamed ?? [];
  if (list.length === 0 && moved.length === 0) { return null; }
  const title = t(titleKey);
  const rest = list.length - SHOWN;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-1">
      <h3 className={H3}>{title}<span className={COUNT}>{list.length}</span></h3>
      {list.length > 0 ? (
        <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
          {(all ? list : list.slice(0, SHOWN)).map((f) => <FeatureItem key={f.key} f={f} story={story} link={link} />)}
        </ul>
      ) : null}
      {rest > 0 ? (
        <div className="-ml-3">
          <Button type="button" size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
            {all ? t("changes.note.less") : t("changes.features.more", { count: rest })}
          </Button>
        </div>
      ) : null}
      {moved.length > 0 ? (
        <div className="flex min-w-0 flex-col gap-1 pt-1">
          <h4 className={H4}>{t("changes.note.renamed")}<span className={COUNT}>{moved.length}</span></h4>
          <ul aria-label={t("changes.note.renamed")} className="flex min-w-0 flex-col">
            {moved.map((r) => (
              <li key={`${r.repo}#${r.id}`} className="flex min-w-0 flex-wrap items-center gap-x-2 text-sm">
                <span className="text-fg-muted">{r.prevName}</span>
                <span aria-hidden="true" className="text-fg-muted">→</span>
                <AppLink to={featureHref(r.id)} className={LINK}>{r.name}</AppLink>
                <Badge tone="neutral" variant="weak">{r.repo}</Badge>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}

export function AddedSection({ list, story }: { list: NoteFeature[]; story?: Story | null }) {
  return <FeatureSection titleKey="changes.note.added" list={list} story={story} link />;
}

export function ChangedSection({ list, story }: { list: NoteFeature[]; story?: Story | null }) {
  return <FeatureSection titleKey="changes.note.changed" list={list} story={story} link />;
}

export function RemovedSection({ list, renamed, story }: { list: NoteFeature[]; renamed: NoteRenamed[]; story?: Story | null }) {
  return <FeatureSection titleKey="changes.note.removed" list={list} renamed={renamed} story={story} link={false} />;
}
