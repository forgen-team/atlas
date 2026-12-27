import { useSearchParams } from "react-router-dom";
import { ErrorState, ListSkeleton } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { usePageActions, useScreenTitle, useScreenWidth } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { useEvalItems } from "./eval/api";
import { AuditSection } from "./eval/AuditSection";
import { GoldenSection } from "./eval/GoldenSection";
import { ItemsSection } from "./eval/ItemsSection";
import { RunsSection } from "./eval/RunsSection";
import { RunView } from "./eval/RunView";

function EvalHome({ ws }: { ws: string }) {
  const items = useEvalItems(ws);
  return (
    <div className="flex w-full min-w-0 flex-col gap-8">
      <ItemsSection ws={ws} />
      <RunsSection ws={ws} itemCount={items.data?.items?.length ?? 0} />
      <GoldenSection ws={ws} />
      <AuditSection ws={ws} />
    </div>
  );
}

/** S9 평가 `#/ops/eval` · 실행 `#/ops/eval?run=<id>`(설계 §3, §10 S21). */
export function EvalPage() {
  const t = useT();
  const [params] = useSearchParams();
  const runId = params.get("run");
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  usePageActions(null);
  useScreenTitle(runId ? t("ops.eval.run_title") : null);
  useScreenWidth("full"); // 표·평가 결과 = 캔버스 종류(app/screen-width.ts)
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!workspace) { return <SetupEmpty />; }
  if (runId) {
    // 단독판 ← 는 화면 틀(Page back, sections.backFor)이 그린다 — Witems 안에서는 셸 ←(D8)
    return <RunView ws={workspace.id} runId={runId} />;
  }
  return <EvalHome ws={workspace.id} />;
}
