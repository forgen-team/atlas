import { List, ListRow, Section } from "@forgen-team/ui";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { usePageActions } from "@/src/shared/lib/screen-chrome";

// 복습으로 보내기(punisher)는 사내판만 — 공개 빌드(__PUNISHER__ 꺼짐)에는 화면·API 가 없다.
const ROWS: Array<{ to: string; title: MessageKey; meta: MessageKey }> = [
  { to: "/settings/collect", title: "settings.hub.collect", meta: __WITEMS__ ? "settings.hub.collect_meta_witems" : "settings.hub.collect_meta" },
  { to: "/settings/noise", title: "settings.hub.noise", meta: "settings.hub.noise_meta" },
  { to: "/settings/users", title: "settings.hub.users", meta: "settings.hub.users_meta" },
  { to: "/settings/ai", title: "settings.hub.ai", meta: "settings.hub.ai_meta" },
  ...(__PUNISHER__ ? [{ to: "/settings/export", title: "settings.hub.export", meta: "settings.hub.export_meta" } as const] : []),
];

/** ⑫ 설정 허브 `/settings`(재설계 §2-2, T-settings 허브) — 하위 화면(공개판 4개·사내판 5개)으로 가는 행만. 페이지 동작 없음. */
export function SettingsPage() {
  const t = useT();
  usePageActions(null);
  return (
    <div className="flex w-full min-w-0 flex-col">
      <Section variant="card" aria-label={t("settings.hub.label")}>
        <List aria-label={t("settings.hub.list")}>
          {ROWS.map((r) => <ListRow key={r.to} title={t(r.title)} meta={t(r.meta)} href={r.to} />)}
        </List>
      </Section>
    </div>
  );
}
