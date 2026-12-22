import { afterEach, describe, expect, it } from "vitest";
import { getLang, setLang } from "@/src/shared/i18n";
import { edgeKindText } from "../labels";

describe("edgeKindText", () => {
  const before = getLang();
  afterEach(() => { setLang(before); });

  it("names a field use (a column the change touches) in both languages", () => {
    setLang("ko");
    expect(edgeKindText("field")).toBe("필드 사용");
    setLang("en");
    expect(edgeKindText("field")).toBe("Field use");
  });

  it("keeps an unknown kind as it is", () => {
    expect(edgeKindText("brand_new_kind")).toBe("brand_new_kind");
  });
});

describe("shortShas", () => {
  it("40자 커밋 해시만 앞 7자로 줄이고 나머지 이름은 그대로", async () => {
    const { shortShas } = await import("../ResultView");
    const a = "4ffb5aaf99eebd36b604cb78402dcfacb1b73b35", b = "20dea8d9c15892c08df20975ed53d2b74bae223e";
    expect(shortShas(`shop-api ${a}..${b}`)).toBe("shop-api 4ffb5aa..20dea8d");
    expect(shortShas("shop-api src/users.ts#deadbeef")).toBe("shop-api src/users.ts#deadbeef");
  });
});
