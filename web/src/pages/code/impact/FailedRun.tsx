import { Button, EmptyState } from "@forgen-team/ui";
import { useCollectNowAction } from "@/src/app/chrome";
import { useIsWitemsMode } from "@/src/shared/api/app-mode";
import { useT } from "@/src/shared/i18n";
import type { ImpactRun } from "./api";

/** 실패한 분석: 서버가 준 한 줄(errorMessage) + 할 수 있는 길. 내부 오류 원문(run.error)은 보이지 않는다. */
export function FailedRun({ run }: { run: ImpactRun }) {
  const witems = useIsWitemsMode();
  const collectNow = useCollectNowAction();
  const noExtract = run.errorCode === "NO_EXTRACT";
  const t = useT();
  const fallback = t("code.failed.fallback");
  const way = noExtract ? t(__WITEMS__ && witems ? "code.failed.way_mac" : "code.failed.way_now") : null;
  return (
    <EmptyState
      title={t("code.failed.title")}
      description={way ? <>{run.errorMessage ?? fallback}<br />{way}</> : (run.errorMessage ?? fallback)}
      action={noExtract && !witems && collectNow ? <Button variant="primary" onClick={() => collectNow()}>{t("code.failed.collect")}</Button> : undefined}
    />
  );
}
