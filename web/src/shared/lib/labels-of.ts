import { t, type MessageKey } from "@/src/shared/i18n";

/**
 * 이름표 표(Record<값, 글자>)를 사전 키로 만든다 — 읽을 때마다 지금 화면 언어의 글자를 돌려준다.
 * 모양(Record<K, string>)은 그대로라 표를 쓰는 쪽(Object.keys·[값])은 바꿀 것이 없다.
 */
export function labelsOf<K extends string>(keys: Record<K, MessageKey>): Record<K, string> {
  const out = {} as Record<K, string>;
  for (const k of Object.keys(keys) as K[]) {
    Object.defineProperty(out, k, { get: () => t(keys[k]), enumerable: true });
  }
  return out;
}
