import { ErrorState, ListSkeleton } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { ExportSection } from "./ExportSection";

/** ⑰ 복습으로 보내기 `/settings/export`(옛 punisher 내보내기). 페이지 동작 없음. */
export function ExportPage() {
  usePageActions(null);
  const readOnly = useReadOnly();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  if (isLoading) { return <ListSkeleton rows={3} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!workspace) { return <SetupEmpty />; }
  return (
    <div className="flex w-full min-w-0 flex-col">
      <ExportSection ws={workspace.id} readOnly={readOnly} />
    </div>
  );
}
