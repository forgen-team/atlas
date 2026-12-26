import { useState } from "react";
import { Download, Pencil, Plus, Upload } from "lucide-react";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { Button, Chip, ErrorState, IconButton, List, ListRow, ListSkeleton, Menu, SegmentedControl, SegmentedControlItem, useConfirm, type MenuItemDef } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { exportUrl, useDeleteItem, useEvalItems, useSaveItem, type Distribution, type EvalItem, type ItemType } from "./api";
import { ImportPanel } from "./ImportPanel";
import { ItemForm } from "./ItemForm";
import { confirmedDraftNote, isUnconfirmedDraft, TYPE_LABELS } from "./labels";

/** 유형별 배분 현황 vs 목표(8/10/8/6/4/4) — 칩을 누르면 그 유형만 본다. 숫자에 색을 입히지 않는다(정책 P4 — 색은 상태에만, 점검 A9). */
function DistributionChips({ dist, filter, onFilter }: { dist: Distribution[]; filter: ItemType | null; onFilter: (t: ItemType | null) => void }) {
  const t = useT();
  const total = dist.reduce((n, d) => n + d.count, 0);
  const target = dist.reduce((n, d) => n + d.target, 0);
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm text-fg-secondary">{t("ops.items.count")} <strong className="text-fg tabular-nums">{total}</strong> / {t("ops.items.target", { target })}</p>
      <ul aria-label={t("ops.items.distribution")} className="flex flex-wrap gap-2">
        {dist.map((d) => (
          <li key={d.type}>
            <Chip selected={filter === d.type} onSelectedChange={(on) => onFilter(on ? d.type : null)}>
              {/* 칩 안은 flex 라 낱말 사이 공백이 사라진다 — 한 덩어리로 */}
              <span>{TYPE_LABELS[d.type] ?? d.label} <span className="tabular-nums">{d.count}/{d.target}</span></span>
            </Chip>
          </li>
        ))}
      </ul>
    </div>
  );
}

type Review = "all" | "draft" | "confirmed";

/** 사람 확인 전 자동 초안만 / 확인된 것만 보기(설계 §12.1). */
function ReviewChips({ items, value, onChange }: { items: EvalItem[]; value: Review; onChange: (v: Review) => void }) {
  const t = useT();
  const drafts = items.filter((it) => isUnconfirmedDraft(it.note)).length;
  const chips: Array<{ id: Review; label: string }> = [
    { id: "all", label: t("ops.items.filter_all", { count: items.length }) },
    { id: "confirmed", label: t("ops.items.filter_confirmed", { count: items.length - drafts }) },
    { id: "draft", label: t("ops.items.filter_draft", { count: drafts }) },
  ];
  return (
    // 폰 390 에서 "사람 확인 / 전 40" 처럼 두 줄로 깨지지 않게 글자는 한 줄, 넘치면 이 줄만 가로로 민다(점검 A9)
    <div className="-my-1 max-w-full self-start overflow-x-auto py-1 [scrollbar-width:none]">
      <SegmentedControl aria-label={t("ops.items.review")} value={value} onValueChange={(v) => onChange(v as Review)}>
        {chips.map((c) => <SegmentedControlItem key={c.id} value={c.id} className="whitespace-nowrap">{c.label}</SegmentedControlItem>)}
      </SegmentedControl>
    </div>
  );
}

/** 문항 행: 제목 = 질문, meta = 유형 · 자료에 없음 · 근거 위치 · 메모, 배지 `사람 확인 전`. 오른쪽은 편집 아이콘 1 + ⋯(확인함으로 표시 · 삭제) — 정책 21 C-9. */
function ItemRow({ item, onEdit, onDelete, onConfirm }: { item: EvalItem; onEdit: () => void; onDelete: () => void; onConfirm: () => void }) {
  const t = useT();
  const draft = isUnconfirmedDraft(item.note);
  const facts = [TYPE_LABELS[item.type], item.answerable ? "" : t("ops.items.not_in_data"), item.refs.length ? t("ops.items.refs", { count: item.refs.length }) : ""].filter(Boolean).join(" · ");
  const menu: MenuItemDef[] = [
    ...(draft ? [{ key: "confirm", label: t("ops.items.mark_confirmed"), onSelect: onConfirm }] : []),
    { key: "delete", label: t("ops.delete"), danger: true, onSelect: onDelete },
  ];
  return (
    <ListRow title={item.question} meta={item.note ? `${facts} · ${item.note}` : facts} metaLines={2}
      badge={draft ? { label: t("ops.items.draft"), tone: "neutral" } : undefined}
      trailing={(
        <span className="flex items-center gap-1">
          <IconButton onClick={onEdit} aria-label={t("ops.items.edit_label", { question: item.question })} icon={<Pencil />} />
          <Menu label={t("ops.items.actions_label", { question: item.question })} items={menu} />
        </span>
      )} />
  );
}

type Panel = { kind: "add" } | { kind: "edit"; item: EvalItem } | { kind: "import" } | null;

/** 골든 세트 문항 목록·배분·추가/편집/가져오기/내보내기(설계 §3 S9). */
export function ItemsSection({ ws }: { ws: string }) {
  const t = useT();
  const items = useEvalItems(ws);
  const remove = useDeleteItem(ws);
  const save = useSaveItem(ws);
  const [filter, setFilter] = useState<ItemType | null>(null);
  const [review, setReview] = useState<Review>("all");
  const [panel, setPanel] = useState<Panel>(null);
  const confirm = useConfirm();
  if (items.isLoading) { return <ListSkeleton rows={3} />; }
  if (items.error || !items.data) { return <ErrorState onRetry={() => void items.refetch()} description={describeError(items.error)} />; }
  const all = items.data.items ?? [];
  const list = all.filter((it) => (!filter || it.type === filter)
    && (review === "all" || (review === "draft") === isUnconfirmedDraft(it.note)));
  const confirmItem = (it: EvalItem) => {
    const { id, createdAt: _c, updatedAt: _u, ...input } = it;
    save.mutate({ id, input: { ...input, note: confirmedDraftNote(it.note) } }, { onSuccess: () => notify(t("ops.items.marked_confirmed")) });
  };
  const askDelete = async (it: EvalItem) => {
    const ok = await confirm({
      title: t("ops.items.delete_title"),
      description: t("ops.items.delete_description", { question: it.question }),
      confirmLabel: t("ops.items.delete_confirm"),
      tone: "danger",
    });
    if (ok) { remove.mutate(it.id, { onSuccess: () => notify(t("ops.items.deleted")) }); }
  };
  return (
    <section aria-labelledby="eval-items-heading" className="flex flex-col gap-3">
      <h2 id="eval-items-heading" className="text-base">{t("ops.items.heading")}</h2>
      <DistributionChips dist={items.data.distribution} filter={filter} onFilter={setFilter} />
      <ReviewChips items={all} value={review} onChange={setReview} />
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => setPanel({ kind: "add" })}><Plus className="h-4 w-4" aria-hidden="true" />{t("ops.item.add")}</Button>
        <Button onClick={() => setPanel({ kind: "import" })}><Upload className="h-4 w-4" aria-hidden="true" />{t("ops.import")}</Button>
        <Button asChild variant="ghost"><a href={exportUrl(ws, "json")} download><Download className="h-4 w-4" aria-hidden="true" />JSON</a></Button>
        <Button asChild variant="ghost"><a href={exportUrl(ws, "csv")} download><Download className="h-4 w-4" aria-hidden="true" />CSV</a></Button>
      </div>
      {panel?.kind === "add" ? <ItemForm ws={ws} onDone={() => setPanel(null)} /> : null}
      {panel?.kind === "edit" ? <ItemForm key={panel.item.id} ws={ws} item={panel.item} onDone={() => setPanel(null)} /> : null}
      {panel?.kind === "import" ? <ImportPanel ws={ws} onDone={() => setPanel(null)} /> : null}
      {list.length === 0 ? (
        <p className="rounded-xl border border-dashed border-line px-4 py-6 text-center text-sm text-fg-secondary">
          {filter || review !== "all" ? t("ops.items.empty_filtered") : t("ops.items.empty")}
        </p>
      ) : (
        <List aria-label={t("ops.items.list")}>
          {list.map((it) => <ItemRow key={it.id} item={it} onEdit={() => setPanel({ kind: "edit", item: it })} onDelete={() => void askDelete(it)} onConfirm={() => confirmItem(it)} />)}
        </List>
      )}
    </section>
  );
}
