import { useCallback } from "react";
import { useLocation } from "react-router-dom";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { featureHref, featureOfTarget, useFeatures } from "./api";

/** 기능 페이지 안 자리: 코드 위치(펼친다) · 주의할 규칙. */
export type FeaturePlace = "code" | "watch";

/**
 * 영향 결과·근거의 코드와 규칙 → 그것이 든 기능 페이지의 그 자리(`#code`·`#watch`). 든 기능이 없으면 undefined(링크 없이 글로 둔다).
 * 지금 보고 있는 기능 페이지면 주소의 나머지(`?run=` 등)를 지켜 결과가 닫히지 않게 한다.
 */
export function useFeatureLinks(): { file: (key: string) => string | undefined; card: (id: string) => string | undefined } {
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const features = useFeatures(ws).data?.features;
  const { pathname, search } = useLocation();
  const at = useCallback((id: string, place: FeaturePlace) => {
    const page = featureHref(id);
    return `${page === pathname ? `${pathname}${search}` : page}#${place}`;
  }, [pathname, search]);
  const file = useCallback((key: string) => {
    const f = featureOfTarget(features ?? [], key);
    return f ? at(f.id, "code") : undefined;
  }, [features, at]);
  const card = useCallback((id: string) => {
    const f = (features ?? []).find((x) => (x.cards ?? []).includes(id));
    return f ? at(f.id, "watch") : undefined;
  }, [features, at]);
  return { file, card };
}
