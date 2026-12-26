import { ErrorState } from "@forgen-team/ui";
import { Component, type ErrorInfo, type ReactNode } from "react";
import { t } from "@/src/shared/i18n";

interface Props {
  /** 바뀌면 오류를 잊고 다시 그린다 — 셸은 주소(pathname)를 넘겨, 다른 화면으로 가면 그 화면이 그대로 뜬다. */
  resetKey: string;
  children: ReactNode;
}

interface State {
  error: Error | null;
}

/**
 * 화면 하나의 오류 경계. 셸(단독판 AppShell · Witems WitemsShell)이 본문(Outlet)만 감싸서,
 * 한 화면이 그리다 던져도 머리말·메뉴·다른 화면은 살아 있다(oss-r1 M2: 영향 결과 하나가 앱 전체를 비웠다).
 * 패키지에는 오류 경계가 없어 React 클래스 경계 + 패키지 ErrorState 로 그린다.
 */
export class RouteErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("atlas: 화면을 그리다 멈췄어요", error, info.componentStack);
  }

  componentDidUpdate(prev: Props) {
    if (prev.resetKey !== this.props.resetKey && this.state.error) {
      this.setState({ error: null });
    }
  }

  render() {
    if (this.state.error) {
      return (
        <ErrorState
          title={t("common.route_error.title")}
          description={t("common.route_error.description")}
          onRetry={() => this.setState({ error: null })}
        />
      );
    }
    return this.props.children;
  }
}
