import { pageWidthOfKind, type PageKind, type PageWidth } from "@forgen-team/ui";
import type { ScreenWidth } from "@/src/shared/lib/screen-chrome";
import { underPath } from "./sections";

/**
 * atlas 화면 폭 규칙 — 앱은 화면 종류만 고르고 폭은 키트(@forgen-team/ui pageWidthOfKind, 정책 20 §7)가 정한다.
 * 셸(AppShell·WitemsShell)이 이 값으로 Page 를 그리고 Witems 셸에도 ctx.setPageWidth 로 같은 값을 넘긴다(머리줄이 본문 폭에서 끝난다).
 * 한 틀 = 앱 자리 전체(정책 20 §7 C-8 개정 4, 2026-12-16): 모든 화면이 앱 자리 왼쪽 끝(단독판은 창 바깥 여백 안쪽)에서 시작하고,
 * split 은 앱 자리를 채우며 read 는 768 로 왼쪽에 붙는다 — 화면을 옮겨도 시작선이 움직이지 않는다.
 *
 * | 종류 | 폭 | 화면 |
 * |---|---|---|
 * | split | 앱 자리 전체(상한 없음 — 목록+상세·홈) | 기능 `/`(첫 사용 카드 포함 — 첫 수집이 끝나 목록으로 바뀔 때 폭이 튀지 않게, 감사 r7 S14)·기능 페이지 `/features/:id`, 답 `/answers`·대화 `/answers/:id`(흐름도가 놓인 칸 폭을 쓴다), 변경 영향 `/impact`·결과 `/impact/runs/:id`(결과 그래프가 넓은 칸을 쓴다), 평가, 없는 주소 |
 * | read | 768 (읽기·폼, 왼쪽에 붙음) | 설정 전부 |
 *
 * - 없는 주소(404)·옛 주소는 split — 머리줄 '설정' 버튼이 기능 화면과 같은 자리(오른쪽 끝)에 온다(감사 S9).
 *
 * - 한 화면 안에서는 필터·탭·보기를 바꿔도 폭이 같다(정책 20 §7 "한 화면에 폭이 다른 템플릿을 섞지 않는다").
 *   그래서 폭은 쿼리를 보지 않는다.
 * - 설정은 하위 화면끼리 폭이 튀지 않게 read 하나(QA-27) — chiron 설정과도 같은 768(셸 점검 2026-12-02 #28).
 * - 화면이 useScreenWidth 로 알린 값은 `/` 에서만 읽는다. 다른 화면의 선언은 이 표가 덮는다.
 */
export function screenKindOf(pathname: string, declared: ScreenWidth | null = null): PageKind {
  if (pathname === "/") { return declared === "default" ? "read" : "split"; }
  return underPath(pathname, "/settings") ? "read" : "split";
}

export function screenWidthFor(pathname: string, declared: ScreenWidth | null): PageWidth {
  return pageWidthOfKind(screenKindOf(pathname, declared));
}
