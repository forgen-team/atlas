import { Button } from "@forgen-team/ui";
import { CollectorProgress } from "@/src/pages/today/CollectProgress";
import { describeError } from "@/src/shared/api/client";
import { t as tNow, useT, type MessageKey } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { useRequestCollectNow, type CollectRequest, type CollectionState, type PlanWorkspace } from "./collect-plan-api";

/** 지금 모으기 단계 이름 `받음 → 수집 → 분석 → 올림`(화면 언어). */
export const wStages = (t: (key: MessageKey) => string = tNow): string[] =>
  [t("settings.step.received"), t("settings.step.collect"), t("settings.step.analyze"), t("settings.step.upload")];
const STAGE_AT: Record<CollectRequest["stage"], number> = { requested: 0, received: 1, collect: 1, analyze: 2, upload: 3 };

/** 남은 요청 중 가장 뒤처진 단계(여럿이면 모두 끝나야 다음으로 보인다). */
export function requestStage(requests: CollectRequest[]): number {
  return Math.min(...requests.map((r) => STAGE_AT[r.stage] ?? 0));
}

/**
 * W [지금 모으기]: 고른 작업 공간(일시 중지 제외)마다 요청을 남긴다. 요청이 있으면 버튼 대신 `받음 → 수집 → 분석 → 올림`,
 * 맥이 요청을 확인하지 않으면(예전 수집기·맥 꺼짐) 한 줄을 더한다 — 요청은 남아 다음 정기 수집 때 반영된다.
 */
export function CollectNowW({ workspaces, check }: { workspaces: PlanWorkspace[]; check: CollectionState["requestCheck"] }) {
  const t = useT();
  const request = useRequestCollectNow();
  const pending = workspaces.flatMap((w) => (w.request ? [w.request] : []));
  const ids = workspaces.filter((w) => !w.paused).map((w) => w.id);
  if (pending.length > 0) {
    return (
      <div className="flex flex-col gap-2">
        <CollectorProgress stages={wStages(t)} current={requestStage(pending)} />
        {check?.recent ? null : <p className="text-sm text-fg-secondary">{t("settings.collect.update_collector")}</p>}
      </div>
    );
  }
  const run = () => request.mutate(ids, {
    onSuccess: () => notify(t("settings.collect.now_requested")),
    onError: (err) => notify(describeError(err), "error"),
  });
  return <div><Button variant="primary" disabled={ids.length === 0 || request.isPending} onClick={run}>{t("settings.collect_now")}</Button></div>;
}
