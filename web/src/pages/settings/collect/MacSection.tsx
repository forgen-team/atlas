import { useState } from "react";
import { Button, ErrorState, List, ListRow, Menu, Section, Skeleton, useConfirm } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { t, useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { TokenSheet } from "@/src/pages/today/SetupDialogs";
import { useAppMode } from "@/src/shared/api/app-mode";
import { useCollectorToken, useCreateCollectorToken, useRevokeCollectorToken, type CollectorToken } from "../maclink-api";
import type { CollectionState } from "./collect-plan-api";
import { ago, StatusDot } from "./parts";

type Report = Pick<CollectionState, "inventory" | "report">;

function linkedMeta(tok: CollectorToken, r: Report): string {
  const parts = [tok.lastUsedAt ? t("settings.collect.mac_responded", { ago: ago(tok.lastUsedAt) }) : t("settings.collect.token_made", { ago: ago(tok.createdAt) })];
  if (r.inventory) { parts.push(t("settings.collect.repos_reported", { count: r.inventory.repos.length })); }
  if (r.report?.error) { parts.push(t("settings.collect.problem", { error: r.report.error })); }
  return parts.join(" · ");
}

/** 토큰 만들기·새로 만들기(확인 창)·폐기. 새 토큰은 대화상자에서 한 번만 보인다. */
function useTokenActions(onToken: (token: string) => void) {
  const create = useCreateCollectorToken();
  const revoke = useRevokeCollectorToken();
  const confirm = useConfirm();
  const fail = (err: unknown) => notify(describeError(err), "error");
  const make = () => create.mutate(undefined, { onSuccess: (r) => onToken(r.token), onError: fail });
  const rotate = async () => {
    const ok = await confirm({
      title: t("settings.collect.rotate_title"),
      description: t("settings.collect.rotate_desc"),
      confirmLabel: t("settings.collect.rotate_confirm"),
    });
    if (ok) { make(); }
  };
  const drop = async () => {
    const ok = await confirm({ title: t("settings.collect.revoke_title"), description: t("settings.collect.revoke_desc"), confirmLabel: t("settings.collect.revoke_confirm"), tone: "danger" });
    if (ok) { revoke.mutate(undefined, { onSuccess: () => notify(t("settings.collect.revoked")), onError: fail }); }
  };
  return { make, rotate, drop, busy: create.isPending || revoke.isPending };
}

/**
 * 설정 › 수집 맨 위 `맥` 구역(W, 재설계 §2-8·§3-6): 연결 상태 · 마지막 응답 · [맥 연결 토큰 만들기]/[토큰 새로 만들기].
 * 토큰은 대화상자에서 한 번만 보이고 맥 터미널에 붙여 넣을 명령 한 줄을 함께 준다(오늘 첫 사용과 같은 대화상자).
 */
export function MacSection({ report }: { report: Report }) {
  const tr = useT();
  const state = useCollectorToken();
  const target = useAppMode().data?.publishTo ?? `https://${tr("settings.collect.witems_address")}/apps-api/atlas`;
  const [token, setToken] = useState<string | null>(null);
  const act = useTokenActions(setToken);
  const tok = state.data;
  return (
    <Section title={tr("settings.collect.mac")}>
      {state.isLoading ? <Skeleton lines={1} />
        : state.error ? <ErrorState onRetry={() => void state.refetch()} description={describeError(state.error)} />
        : (
          <List aria-label={tr("settings.collect.mac_link")}>
            {tok ? (
              <ListRow leading={<StatusDot health={tok.lastUsedAt ? "ok" : "idle"} />} title={tok.lastUsedAt ? tr("settings.collect.mac_linked") : tr("settings.collect.mac_silent")} meta={linkedMeta(tok, report)}
                trailing={<div className="flex items-center gap-1">
                  <Button size="sm" disabled={act.busy} onClick={() => void act.rotate()}>{tr("settings.collect.new_token")}</Button>
                  <Menu label={tr("settings.collect.mac_more")} items={[{ key: "revoke", label: tr("settings.collect.revoke_token"), danger: true, onSelect: () => void act.drop() }]} />
                </div>} />
            ) : (
              <ListRow leading={<StatusDot health="idle" />} title={tr("settings.collect.no_mac")} meta={tr("settings.collect.no_mac_hint")}
                trailing={<Button size="sm" variant="primary" disabled={act.busy} onClick={act.make}>{tr("settings.collect.make_token")}</Button>} />
            )}
          </List>
        )}
      {token ? <TokenSheet open onOpenChange={(open) => { if (!open) { setToken(null); } }} token={token} target={target} /> : null}
    </Section>
  );
}
