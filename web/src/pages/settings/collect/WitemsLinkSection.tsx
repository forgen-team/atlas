import { useState } from "react";
import { Button, List, ListRow, Section, Skeleton, useConfirm } from "@forgen-team/ui";
import { CommandSheet } from "@/src/pages/today/SetupDialogs";
import { describeError } from "@/src/shared/api/client";
import { t, useT, type MessageKey } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { isRunning, useFullSync, type FullSyncState } from "./fullsync-api";
import { ago, StatusDot } from "./parts";
import { useDisconnectWitems } from "./witems-link-api";

const SETUP_COMMAND = "atlas collector --setup && atlas collector --install-agent";

/** 맥 → Witems 연결은 이 맥 전체에 하나(collector.json) — 작업 공간 하나의 /publish/full 로 읽는다. */
export interface WitemsLink {
  loading: boolean;
  /** 이 맥이 Witems 와 연결됨(결정 4: 그러면 수집 구성의 주인은 Witems) */
  linked: boolean;
  target?: string;
  state?: FullSyncState;
}

export function useWitemsLink(ws: string | null): WitemsLink {
  const q = useFullSync(ws);
  const state = q.data;
  return { loading: Boolean(ws) && q.isLoading, linked: Boolean(state?.connection.configured), target: state?.connection.target, state };
}

const TRIGGER: Record<string, MessageKey> = { manual: "settings.collect.trigger.manual", daily: "settings.collect.trigger.daily", cli: "settings.collect.trigger.cli" };

function linkedMeta(s: FullSyncState): string {
  const parts = [s.connection.target ?? ""];
  if (s.run && isRunning(s.run)) { parts.push(t("settings.collect.uploading", { sent: s.run.progress.sent, chunks: s.run.progress.chunks })); }
  else if (s.last) {
    const how = TRIGGER[s.last.trigger];
    parts.push(s.last.ok
      ? t("settings.collect.uploaded", { ago: ago(s.last.at), trigger: how ? t(how) : s.last.trigger })
      : t("settings.collect.upload_failed_at", { ago: ago(s.last.at), error: s.last.error ?? "" }));
  }
  parts.push(s.connection.agent ? t("settings.collect.witems_decides") : t("settings.collect.daily_off"));
  return parts.filter(Boolean).join(" · ");
}

/** [연결 끊기] — 무엇이 멈추는지와 되돌리는 명령을 확인 창에 보인 뒤 끊는다. */
function DisconnectButton() {
  const tr = useT();
  const confirm = useConfirm();
  const disconnect = useDisconnectWitems();
  const ask = async () => {
    const ok = await confirm({
      title: tr("settings.collect.disconnect_title"),
      description: <>{tr("settings.collect.disconnect_desc")} <code>{SETUP_COMMAND}</code></>,
      confirmLabel: tr("settings.collect.disconnect"),
      tone: "danger",
    });
    if (!ok) { return; }
    disconnect.mutate(undefined, {
      onSuccess: () => notify(tr("settings.collect.disconnected")),
      onError: (err) => notify(describeError(err), "error"),
    });
  };
  return <Button size="sm" disabled={disconnect.isPending} onClick={() => void ask()}>{tr("settings.collect.disconnect")}</Button>;
}

/**
 * 설정 › 수집 맨 위 `Witems 연결` 구역(S, 재설계 §3-6). 연결은 맥 터미널(`atlas collector --setup`)에서 하므로
 * [연결]은 그 명령 한 줄을 주는 대화상자다. 연결됨이면 [연결 끊기].
 */
export function WitemsLinkSection({ link }: { link: WitemsLink }) {
  const tr = useT();
  const [open, setOpen] = useState(false);
  const s = link.state;
  const failed = Boolean(s?.last && !s.last.ok);
  return (
    <Section title={tr("settings.collect.witems_link")}>
      {link.loading ? <Skeleton lines={1} /> : (
        <List aria-label={tr("settings.collect.witems_link")}>
          {link.linked && s ? (
            <ListRow leading={<StatusDot health={failed ? "warn" : "ok"} />} title={tr("settings.collect.connected")} meta={linkedMeta(s)} metaLines={2}
              trailing={<DisconnectButton />} />
          ) : (
            <ListRow leading={<StatusDot health="idle" />} title={tr("settings.collect.not_connected")} meta={s?.connection.error ?? tr("settings.collect.connect_hint")}
              trailing={<Button size="sm" variant="primary" onClick={() => setOpen(true)}>{tr("settings.collect.connect")}</Button>} />
          )}
        </List>
      )}
      <CommandSheet open={open} onOpenChange={setOpen} title={tr("settings.collect.witems_link")} label={tr("settings.collect.in_terminal")} command={SETUP_COMMAND} />
    </Section>
  );
}
