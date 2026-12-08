import { useT, type MessageKey } from "@/src/shared/i18n";

type T = ReturnType<typeof useT>;

/** AI 지점의 사람 말 이름(L1 → "걸러내기") — 사전에 있으면 화면 언어로, 모르는 지점은 서버 라벨, 그것도 없으면 코드. */
export function pointLabel(t: T, point: string, serverLabel?: string): string {
  const key = `settings.ai.point.${point}`;
  const text = t(key as MessageKey);
  return text === key ? serverLabel || point : text;
}

/** 이름을 앞에, 지점 코드(L1~L10)는 뒤에 작게(읽어 주지 않음) — 전송 기록·CLI 와 맞춰 볼 때만 쓰는 꼬리표. */
export function PointName({ point, label }: { point: string; label?: string }) {
  const t = useT();
  const name = pointLabel(t, point, label);
  return (
    <>
      {name}
      {name === point ? null : <span aria-hidden="true" className="ml-2 font-mono text-xs text-fg-muted">{point}</span>}
    </>
  );
}
