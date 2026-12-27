import { Button, EmptyState } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";

/**
 * 공용 빈 상태(재설계 §1-4·§2-10 "빈 상태 8곳 → 1개"): 작업 공간·수집 자료가 아직 없을 때 묻기·코드·지식이 같이 쓴다.
 * 첫 사용 안내는 처음 화면 `/` 의 첫 사용 카드 한 곳에만 있다 — 여기서는 그리로 보낸다. 첫 사용 카드가 없는 `/`(Witems 서버 등)는 수집 설정으로(to).
 */
export function SetupEmpty({ to = "/" }: { to?: string }) {
  const t = useT();
  return (
    <EmptyState
      title={t("common.setup_empty.title")}
      description={t("common.setup_empty.description")}
      action={<Button asChild variant="primary"><AppLink to={to}>{t("common.setup_empty.action")}</AppLink></Button>}
    />
  );
}
