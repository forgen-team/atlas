import { useId, type ComponentProps } from "react";
import { Button } from "@forgen-team/ui";
import { useAiPointOff } from "@/src/pages/settings/api";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";

/** AI 꺼짐의 짧은 까닭 + 설정 › AI 링크 하나. 모든 AI 버튼이 같은 모양으로 쓴다(oss-r6 N7). */
export function AiOffNote({ id }: { id?: string }) {
  const t = useT();
  return (
    <span id={id} className="text-xs text-fg-muted">
      {t("common.ai_off.reason")}{" "}
      <AppLink to="/settings/ai" className="text-accent-text underline-offset-2 hover:underline">{t("common.ai_off.turn_on")}</AppLink>
    </span>
  );
}

type AiButtonProps = ComponentProps<typeof Button> & { ws: string; point: string };

/** AI 를 부르는 버튼: 서버가 그 지점을 꺼 두었으면 비활성 + 까닭과 설정 링크(AiOffNote). */
export function AiButton({ ws, point, disabled, ...props }: AiButtonProps) {
  const off = useAiPointOff(ws, point);
  const note = useId();
  return (
    <span className="flex flex-wrap items-center gap-2">
      <Button {...props} disabled={off || disabled} aria-describedby={off ? note : undefined} />
      {off ? <AiOffNote id={note} /> : null}
    </span>
  );
}
