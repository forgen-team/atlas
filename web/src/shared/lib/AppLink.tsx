import { forwardRef, type AnchorHTMLAttributes, type MouseEvent } from "react";
import { useNavigate } from "react-router-dom";
import { witemsRuntime } from "@/src/shared/config/runtime";

/** 서버 href(Witems 면 `/apps/atlas/knowledge?tab=review`)에서 셸 basePath 를 떼어 앱 안 경로로 만든다. */
export function appPath(href: string): string {
  const base = witemsRuntime()?.basePath.replace(/\/+$/, "") ?? "";
  if (!base || !href.startsWith(base)) { return href; }
  const rest = href.slice(base.length);
  if (rest === "") { return "/"; }
  return rest.startsWith("/") ? rest : rest.startsWith("?") ? `/${rest}` : href;
}

/** Witems 에서 새 탭으로 열 때 쓸 실제 주소(/apps/atlas/cards, 앱 첫 화면 "/" 는 /apps/atlas), 단독판은 경로 그대로. */
export function appHref(to: string): string {
  const runtime = witemsRuntime();
  if (!runtime) { return to; }
  return to === "/" || to.startsWith("/?") ? `${runtime.basePath}${to.slice(1)}` : `${runtime.basePath}${to}`;
}

interface AppLinkProps extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  to: string;
}

/**
 * 앱 안 이동 링크. 보통 클릭은 라우터로 옮기고(Witems 는 RouteSync 가 셸 주소를 맞춘다),
 * ⌘/Ctrl·가운데 클릭은 브라우저에 맡겨 새 탭에서 같은 화면이 열리게 한다.
 */
export const AppLink = forwardRef<HTMLAnchorElement, AppLinkProps>(function AppLink({ to, onClick, ...rest }, ref) {
  const navigate = useNavigate();
  function handle(event: MouseEvent<HTMLAnchorElement>) {
    onClick?.(event);
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) { return; }
    event.preventDefault();
    navigate(to);
  }
  return <a {...rest} ref={ref} href={appHref(to)} onClick={handle} />;
});
