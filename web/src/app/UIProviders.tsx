import { useEffect, type AnchorHTMLAttributes, type ReactNode } from "react";
import { FeedbackProvider, UIProvider, useToast } from "@forgen-team/ui";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useLang } from "@/src/shared/i18n";
import { dismissNotice, useNotice } from "@/src/shared/lib/notice";

/** @forgen-team/ui 링크(href) → 앱 라우터 링크(AppLink: 라우터 이동, Witems 새 탭 주소). */
function RouterLink({ href, ...rest }: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) {
  return <AppLink to={href} {...rest} />;
}

/** notify()(화면 밖·훅 밖에서 끝난 일의 결과)를 @forgen-team/ui 토스트로 띄운다. 오류는 닫을 때까지 남는다. */
function NoticeToasts() {
  const notice = useNotice();
  const toast = useToast();
  useEffect(() => {
    if (!notice) { return; }
    toast.show(notice.text, { tone: notice.tone === "error" ? "danger" : "neutral" });
    dismissNotice(notice.id);
  }, [notice, toast]);
  return null;
}

/**
 * 부품 공급자 — 라우터 안에 둔다(linkAs 가 라우터를 쓴다). 단독판은 App, Witems 는 mount() 에서 감싼다.
 * Witems: inShell(머리·← 는 셸이 그림), 오버레이는 셸 Shadow DOM 포털(ctx.portal)에.
 * 키트 문구(닫기·다시 시도 …)는 화면 언어(useLang)를 따른다.
 */
export function UIProviders({ inShell = false, portalRoot = null, children }: { inShell?: boolean; portalRoot?: HTMLElement | null; children: ReactNode }) {
  const lang = useLang();
  return (
    <UIProvider linkAs={RouterLink} locale={lang} inShell={inShell} portalRoot={portalRoot}>
      <FeedbackProvider>
        <NoticeToasts />
        {children}
      </FeedbackProvider>
    </UIProvider>
  );
}
