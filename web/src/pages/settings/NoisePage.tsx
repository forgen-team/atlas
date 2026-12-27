import { ErrorState, ListSkeleton, Switch } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { setIncludeNoise, useIncludeNoise } from "@/src/shared/lib/noise";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { NoiseSection } from "./NoiseSection";

/** 전역 노이즈 스위치(재설계 결정 10) — 이 브라우저에만 기억한다. 켜져 있으면 코드·묻기 도구줄에 칩이 보인다. */
function NoiseSwitch() {
  const t = useT();
  const on = useIncludeNoise();
  return (
    <div className="flex flex-col gap-1">
      <Switch label={t("settings.noise.switch")} checked={on} onCheckedChange={setIncludeNoise} />
      <span className="text-xs text-fg-muted">{t("settings.noise.switch_note")}</span>
      <span className="text-xs text-fg-muted">{t("settings.noise.switch_scope")}</span>
    </div>
  );
}

function WorkspaceRules() {
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const readOnly = useReadOnly();
  if (isLoading) { return <ListSkeleton rows={3} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!workspace) { return <SetupEmpty />; }
  return <NoiseSection ws={workspace.id} readOnly={readOnly} />;
}

/** ⑮ 노이즈 빼기 `/settings/noise`: 스위치 1개 + 작업 공간의 더 뺄 경로·저장소 역할. 페이지 동작 없음. */
export function NoisePage() {
  usePageActions(null);
  return (
    <div className="flex w-full min-w-0 flex-col gap-8">
      <NoiseSwitch />
      <WorkspaceRules />
    </div>
  );
}
