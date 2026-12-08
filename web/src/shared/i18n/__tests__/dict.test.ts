import { describe, expect, it } from "vitest";
import { areas } from "../dict";
import type { Entry } from "../define";
import { tIn } from "../core";

const placeholders = (text: string) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
const forms = (entry: Entry) => (typeof entry === "string" ? [entry] : [entry.one, entry.other]);

describe("화면 문구 사전", () => {
  it.each(Object.entries(areas))("%s: 키는 모두 영역 이름으로 시작하고, en·ko 키가 같다", (area, dict) => {
    const en = Object.keys(dict.en);
    const ko = Object.keys(dict.ko);
    expect(en.filter((k) => !k.startsWith(`${area}.`))).toEqual([]);
    expect([...ko].sort()).toEqual([...en].sort());
  });

  it.each(Object.entries(areas))("%s: 빈 문구가 없고, 같은 키의 en·ko 자리표시자가 같다", (_area, dict) => {
    const en = dict.en as Record<string, Entry>;
    const ko = dict.ko as Record<string, Entry>;
    for (const key of Object.keys(en)) {
      const want = placeholders(forms(en[key])[0]);
      for (const text of [...forms(en[key]), ...forms(ko[key])]) {
        expect(text.trim(), key).not.toBe("");
        expect(placeholders(text), `${key}: ${text}`).toEqual(want);
      }
    }
  });

  it("영역끼리 키가 겹치지 않는다", () => {
    const seen = new Map<string, string>();
    for (const [area, dict] of Object.entries(areas)) {
      for (const key of Object.keys(dict.en)) {
        expect(seen.get(key), key).toBeUndefined();
        seen.set(key, area);
      }
    }
  });

  it("판정 버튼은 화면마다 같은 낱말이고 ko 와 1:1 이다", () => {
    const pairs = [
      ["common.verdict.confirmed", "knowledge.ask.right"],
      ["common.verdict.rejected", "knowledge.ask.wrong"],
    ] as const;
    for (const lang of ["en", "ko"] as const) {
      for (const [a, b] of pairs) expect(tIn(lang, b), `${lang} ${b}`).toBe(tIn(lang, a));
    }
    expect(["en", "ko"].map((l) => tIn(l as "en" | "ko", "common.verdict.confirmed"))).toEqual(["Correct", "맞아요"]);
    expect(["en", "ko"].map((l) => tIn(l as "en" | "ko", "common.verdict.rejected"))).toEqual(["Wrong", "틀려요"]);
    expect(["en", "ko"].map((l) => tIn(l as "en" | "ko", "knowledge.claim.fix"))).toEqual(["Correct with edits", "고쳐서 맞아요"]);
  });

  it("en 에서 판정을 다른 낱말(Right, Fix, then …)로 부르지 않는다", () => {
    const banned = /\bright\b(?! away| now)|fix, then/i;
    for (const dict of Object.values(areas)) {
      for (const [key, entry] of Object.entries(dict.en as Record<string, Entry>)) {
        for (const text of forms(entry)) expect(banned.test(text), `${key}: ${text}`).toBe(false);
      }
    }
  });

  it("en 평가 화면은 판정을 Verdict 한 낱말로 부른다(judgment·judged 섞지 않음, #139 qa)", () => {
    const banned = /\bjudg/i; // judge·judging·judgment·judged 모두(#139 재판정: "Judge whether…" 를 놓침)
    for (const dict of Object.values(areas)) {
      for (const [key, entry] of Object.entries(dict.en as Record<string, Entry>)) {
        if (!key.startsWith("ops.")) continue;
        // {judged} 같은 자리표시 이름은 화면에 안 보이므로 빼고 본다
        for (const text of forms(entry)) expect(banned.test(text.replace(/\{[^}]*\}/g, "")), `${key}: ${text}`).toBe(false);
      }
    }
  });
});
