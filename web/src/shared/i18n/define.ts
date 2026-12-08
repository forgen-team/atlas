/**
 * 영역 사전 한 파일의 모양. en 이 키의 기준이고, ko 는 en 과 같은 키를 빠짐없이·더하지 않고 가진다(타입이 막는다).
 * 값은 글자 하나, 또는 영어 복수형 { one, other } — 고를 때는 params.count 를 본다(1 이면 one, 아니면 other).
 * 자리표시자는 {name} 꼴이고, 같은 키의 en·ko 는 같은 자리표시자를 쓴다(__tests__/dict.test.ts 가 막는다).
 */
export interface Plural {
  one: string;
  other: string;
}

export type Entry = string | Plural;

export interface AreaDict<E extends Record<string, Entry>> {
  en: E;
  ko: { [K in keyof E]: Entry };
}

export function defineDict<const E extends Record<string, Entry>>(dict: { en: E; ko: { [K in keyof E]: Entry } }): AreaDict<E> {
  return dict;
}
