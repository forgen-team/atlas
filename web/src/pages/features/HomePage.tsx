import { ErrorState, ListSkeleton } from "@forgen-team/ui";
import { setupCardOf, useTodayCards } from "@/src/pages/today/api";
import { SetupCard } from "@/src/pages/today/SetupCard";
import { describeError } from "@/src/shared/api/client";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { useAppMode } from "@/src/shared/api/app-mode";
import { FeaturesPage } from "./FeaturesPage";

/**
 * 첫 사용 카드(수집 구성이 끝나기 전). 화면 틀은 기능 목록(split)과 같다 — 첫 수집이 끝나 같은 자리가 기능 목록으로 바뀔 때
 * 폭이 768 → 앱 자리 전체로 튀지 않고, 머리줄 '설정' 버튼이 다른 화면과 같은 오른쪽 끝에 온다(감사 r7 S14).
 * 카드 본문만 읽기 좋은 폭(768)으로 제한해 왼쪽에 둔다.
 */
function Setup({ card, ws }: { card: NonNullable<ReturnType<typeof setupCardOf>>; ws: string | null }) {
  const readOnly = useReadOnly();
  usePageActions(null);
  return <div className="w-full max-w-3xl"><SetupCard card={card} readOnly={readOnly} ws={ws} /></div>;
}

/**
 * 처음 화면 `/`(시안 v2): 첫 사용 중이면 첫 사용 카드, 작업 공간이 없으면 공용 빈 상태(수집 설정으로), 그 밖에는 기능 목록. 첫 사용 판정은 서버 응답 하나(GET /v1/today-cards?detail=1).
 */
export function HomePage() {
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const mode = useAppMode();
  // 모드를 처음 읽는 동안만 기다린다 — 한 번 실패한 모드(구버전 서버 404)는 다시 읽는 동안에도 기다리지 않는다.
  // 기다리면 목록이 내려갔다 올라올 때마다 모드를 다시 읽어 뼈대 ↔ 목록이 끝없이 돈다.
  const modeLoading = mode.isLoading && mode.errorUpdateCount === 0;
  const ws = workspace?.id ?? null;
  const cards = useTodayCards(ws, !isLoading && !error);
  const setup = setupCardOf(cards.data);
  if (isLoading || modeLoading || cards.isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (setup) { return <Setup card={setup} ws={ws} />; }
  // 작업 공간이 아직 없는데 첫 사용 카드도 없으면(Witems 서버·카드를 못 읽음) 빈 기능 목록 대신 수집 설정으로
  if (!workspace) { return <SetupEmpty to="/settings/collect" />; }
  return <FeaturesPage />;
}
