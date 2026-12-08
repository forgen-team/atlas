import { useLocation } from "react-router-dom";

/** 지금 주소(경로+질의)를 보여 주는 탐침 — 이동을 확인한다. */
export function Where() {
  const { pathname, search } = useLocation();
  return <output data-testid="where">{`${pathname}${search}`}</output>;
}
