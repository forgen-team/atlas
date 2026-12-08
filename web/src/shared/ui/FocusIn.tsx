import { useEffect, useRef, type ReactNode } from "react";

const FIELD = "input:not([type=hidden]):not(:disabled), textarea:not(:disabled), select:not(:disabled), button:not(:disabled), [role=combobox]";

/**
 * 시트 안으로 첫 포커스를 옮긴다(QA-16). 옆 시트(desktop="side")는 비모달이라 주소(?new=1)로 바로 열리면
 * 포커스가 시트 밖(페이지)에 남고, 그러면 Esc 도 시트에 닿지 않는다. 시트 본문을 이 컴포넌트로 감싼다.
 * 이미 안에 포커스가 있으면(autoFocus 등) 건드리지 않고, 없으면 첫 입력칸으로(없으면 시트 자체로) 옮긴다.
 */
export function FocusIn({ children }: { children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    // 시트 라이브러리도 열릴 때 자기 포커스를 옮기므로 한 박자 뒤에 본다
    const timer = setTimeout(() => {
      const body = box.current;
      if (!body || body.contains(document.activeElement)) { return; }
      const target = body.querySelector<HTMLElement>(FIELD) ?? body.closest<HTMLElement>("[role=dialog]");
      target?.focus();
    }, 0);
    return () => clearTimeout(timer);
  }, []);
  return <div ref={box} className="contents">{children}</div>;
}
