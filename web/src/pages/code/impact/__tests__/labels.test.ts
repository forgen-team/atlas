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
