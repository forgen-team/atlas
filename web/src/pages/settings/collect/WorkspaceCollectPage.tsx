import { useParams } from "react-router-dom";
import { ListSkeleton } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { useScreenBadge } from "@/src/shared/lib/screen-chrome";
import { useAppMode } from "@/src/shared/api/app-mode";
import { LocalWorkspacePage } from "./LocalWorkspacePage";
import { PlanWorkspacePage } from "./PlanWorkspacePage";

/**
 * 설정 › 수집 › 작업 공간 `/settings/collect/:ws`(⑭, 재설계 §3-6) — 제목 = 이름, 배지 `작업 공간`.
 * W 는 수집 구성(/v1/collection)의 한 작업 공간, S 는 이 맥의 작업 공간. 모드를 읽기 전에는 어느 쪽 API 도 부르지 않는다.
 */
export function WorkspaceCollectPage() {
  const { ws = "" } = useParams();
  const t = useT();
  const mode = useAppMode();
  useScreenBadge(t("settings.workspace"));
  if (mode.isLoading) { return <ListSkeleton rows={4} />; }
  return __WITEMS__ && mode.data?.mode === "witems" ? <PlanWorkspacePage id={ws} /> : <LocalWorkspacePage id={ws} />;
}
