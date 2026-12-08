import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";

/** 기능 페이지에서 보이는 영향 분석: 어느 고칠 곳에서 눌렀는지(at, null 이면 고칠 곳 목록 끝), 그 자리로 내려갈지. */
export interface ShownRun {
  run: string;
  at: string | null;
  reveal: boolean;
}

interface ShownRunState {
  shown: ShownRun | null;
  show: (run: string, at: string | null) => void;
}

const ShownRunContext = createContext<ShownRunState | null>(null);

/**
 * 기능 페이지 안에서 시작한 영향 분석은 주소(?run=)를 바꾸지 않고 이 상태에만 둔다.
 * 앱을 품은 셸은 앱 안 주소 이동을 셸 라우터의 push/replace 로 옮기고, 그 라우터는 이동마다 맨 위로 스크롤한다 —
 * 그래서 주소를 바꾸면 누른 자리를 잃는다. 들어올 때 붙어 온 ?run=(묻기·옛 주소)은 처음 한 번 읽는다.
 */
export function ShownRunProvider({ children }: { children: ReactNode }) {
  const [params] = useSearchParams();
  const incoming = params.get("run");
  const [shown, setShown] = useState<ShownRun | null>(() => (incoming ? { run: incoming, at: null, reveal: true } : null));
  useEffect(() => {
    if (incoming) { setShown((s) => (s?.run === incoming ? s : { run: incoming, at: null, reveal: true })); }
  }, [incoming]);
  const show = (run: string, at: string | null) => setShown({ run, at, reveal: at === null });
  return <ShownRunContext.Provider value={{ shown, show }}>{children}</ShownRunContext.Provider>;
}

/** 기능 페이지 밖(묻기 등)이면 null. */
export function useShownRunContext(): ShownRunState | null {
  return useContext(ShownRunContext);
}
