import { Outlet, useLocation, useMatch, useSearchParams } from "react-router-dom";
import { cn } from "@/src/shared/lib/cn";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { useFeatures } from "./api";
import { AskBar } from "./AskBar";
import { GroupList, GROUPS_SIDE_MIN, groupOf, useShownGroup, useWidth } from "./FeatureGroups";

/**
 * 기능·묻기 한 화면: 위에는 묻기 창 하나, 왼쪽은 업무 묶음, 오른쪽 칸에 기능 목록 · 기능 페이지 · 질문 답 중 하나.
 * 오른쪽 칸만 주소(`/?g=`, `/features/:id`, `/answers/:id`)로 바뀌어 뒤로 가기가 그대로 돈다. 답을 넓게 보면(`?wide=1`) 묶음 칸을 접는다.
 * 작업 공간이 없거나 읽는 중이면 칸 없이 화면만(첫 사용·빈 상태는 화면이 그린다).
 */
export function Workbench() {
  const { workspace } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const list = useFeatures(ws);
  const { pathname } = useLocation();
  const id = useMatch("/features/:id")?.params.id;
  const [params] = useSearchParams();
  const [ref, width] = useWidth();
  const groups = list.data?.groups ?? [];
  const listed = useShownGroup(groups);
  // 목록을 읽기 전·후로 같은 트리 — 다른 트리를 돌려주면 오른쪽 칸(Outlet) 화면이 다시 마운트돼 처음부터 다시 읽는다
  const ready = Boolean(ws && list.data);
  const answer = pathname.startsWith("/answers");
  const wide = answer && params.get("wide") === "1";
  const shown = pathname === "/" ? listed?.id : id ? groupOf(groups, id)?.id : undefined;
  const side = width >= GROUPS_SIDE_MIN;
  const rail = ready && groups.length > 0 && !wide;
  return (
    <div ref={ref} className="flex min-w-0 flex-col gap-4">
      {ready && ws ? <AskBar ws={ws} features={list.data?.features ?? []} /> : null}
      <div className={cn("min-w-0", rail && side ? "grid grid-cols-[13rem_minmax(0,1fr)] gap-6" : "flex flex-col gap-4")}>
        {rail ? <GroupList groups={groups} shown={shown} side={side} /> : null}
        <div className="min-w-0"><Outlet /></div>
      </div>
    </div>
  );
}
