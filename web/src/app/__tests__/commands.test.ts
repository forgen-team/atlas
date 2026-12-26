import { describe, expect, it, vi } from "vitest";
import { filterCommands } from "@forgen-team/ui";
import { buildCommands, COMMAND_LIMIT, distinctFeatures, FEATURE_COMMAND_LIMIT, featureCommandOf } from "../commands";

describe("distinctFeatures (같은 이름 기능)", () => {
  it("이름이 다르면 그대로 둔다", () => {
    expect(distinctFeatures([{ id: "a", label: "주문", area: "판매" }, { id: "b", label: "환불", area: "판매" }]).map((f) => f.label))
      .toEqual(["주문", "환불"]);
  });

  it("이름이 같으면 업무 영역을 붙여 가른다", () => {
    expect(distinctFeatures([{ id: "a", label: "목록", area: "주문" }, { id: "b", label: "목록", area: "회원" }]).map((f) => [f.id, f.label]))
      .toEqual([["a", "목록 · 주문"], ["b", "목록 · 회원"]]);
  });

  it("이름·영역이 모두 같거나 영역이 없어 가를 수 없으면 하나만 둔다", () => {
    expect(distinctFeatures([
      { id: "a", label: "목록", area: "주문" }, { id: "b", label: "목록", area: "주문" }, { id: "c", label: "목록", area: "회원" },
    ]).map((f) => [f.id, f.label])).toEqual([["a", "목록 · 주문"], ["c", "목록 · 회원"]]);
    expect(distinctFeatures([{ id: "a", label: "목록" }, { id: "b", label: "목록" }]).map((f) => f.id)).toEqual(["a"]);
  });
});

describe("buildCommands (결정 17: 기능·묻기 한 화면, 2026-12-09 오너: 변경 영향 섹션 추가)", () => {
  it("공개판(__WITEMS__ 꺼짐) ⌘K 에는 평가(운영 도구)가 없다 — 주소 /ops/eval 은 그대로(oss-r6 N11)", () => {
    vi.stubGlobal("__WITEMS__", false);
    const list = buildCommands(undefined);
    expect(list.map((c) => c.id)).toEqual(["features", "impact", "changes", "collect", "settings"]);
    expect(list.some((c) => c.href === "/ops/eval")).toBe(false);
  });

  it("기능 목록·변경 영향·변경 기록·수집·설정·평가만 있고 묻기·옛 지도·지식 명령은 없다(묻기는 기능 화면 위 창)", () => {
    const list = buildCommands(undefined);
    expect(list.map((c) => c.id)).toEqual(["features", "impact", "changes", "collect", "settings", "eval"]);
    expect(list.find((c) => c.id === "impact")).toMatchObject({ label: "변경 영향", href: "/impact" });
    expect(list.find((c) => c.id === "changes")).toMatchObject({ label: "변경 기록", href: "/changes" });
    expect(list.find((c) => c.id === "features")).toMatchObject({ label: "기능 목록", href: "/" });
    expect(list.some((c) => c.href?.startsWith("/ask") || c.href?.startsWith("/answers"))).toBe(false);
    expect(list.find((c) => c.id === "eval")?.href).toBe("/ops/eval");
  });

  it("지금 모으기는 쓸 수 있을 때만 들어가고 기능 명령은 그 뒤에 기능 페이지로 붙는다", () => {
    const list = buildCommands(() => undefined, [{ id: "orders", label: "주문", area: "판매", words: ["order"] }]);
    expect(list.map((c) => c.id)).toEqual(["features", "impact", "changes", "collect", "settings", "eval", "sync", "feature:orders"]);
    const f = list.at(-1);
    expect(f).toMatchObject({ label: "주문", group: "기능", href: "/features/orders" });
    expect(f?.keywords).toEqual(expect.arrayContaining(["판매", "order"]));
  });

  it("기능 id 는 주소로 인코딩하고, 기능은 42개까지·전체는 50개까지", () => {
    expect(buildCommands(undefined, [{ id: "a b/c", label: "x" }]).at(-1)?.href).toBe("/features/a%20b%2Fc");
    const many = Array.from({ length: 80 }, (_, i) => ({ id: `f${i}`, label: `기능${i}` }));
    const list = buildCommands(() => undefined, many);
    expect(list.filter((c) => c.group === "기능")).toHaveLength(FEATURE_COMMAND_LIMIT);
    expect(list.length).toBeLessThanOrEqual(COMMAND_LIMIT);
    expect(buildCommands(undefined, many).filter((c) => c.group === "기능")).toHaveLength(FEATURE_COMMAND_LIMIT);
  });
});

describe("featureCommandOf (oss-r7 N14·N18: ⌘K 가 묻기와 같은 사전 말로 기능을 찾는다)", () => {
  const api = [
    { id: "auth", name: "Authentication", aliases: ["Register", "Sign up"], terms: ["회원가입", "로그인"] },
    { id: "payment", name: "Gateway", aliases: ["Checkout"], terms: ["payments", "billing", "결제"] },
    { id: "shipment", name: "Shipment", terms: ["출고"] },
  ];
  const find = (q: string) => filterCommands(buildCommands(undefined, api.map((f) => featureCommandOf(f))), q).map((c) => c.id);

  it("한국어 업무 단어와 사전의 다른 영어 낱말이 기능에 걸린다", () => {
    expect(find("회원가입")).toEqual(["feature:auth"]);
    expect(find("payment")).toEqual(["feature:payment"]);
    expect(find("billing")).toEqual(["feature:payment"]);
  });
});
