import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import type { AnswerClaim, PathStep } from "../api";
import { AnswerPath, condGroups, pathHasConds, usesBesidePath } from "../AnswerPath";
import type { UseGroup } from "../AnswerUses";

const PATH: PathStep[] = [
  { kind: "press", layer: "screen", title: "CheckOut.vue", func: "submit", loc: { source: "fe", path: "fe/views/CheckOut.vue", line: 751 }, code: "await save(payload)",
    conds: [{ kind: "branch", when: { line: 749, code: "if (canSave) {" }, then: { line: 751, code: "await save(payload)" } }] },
  { kind: "pass", layer: "client", title: "postReceipt", step: "c", loc: { source: "fe", path: "fe/apis/desk.ts", line: 415 }, code: "api.post('/receipts',", ref: "E1" },
  { kind: "pass", layer: "route", title: "POST /receipts", step: "r", loc: { source: "be", path: "be/routes/receipts.ts", line: 16 }, code: "instance.post( '',", ref: "E2",
    conds: [
      { kind: "guard", then: { line: 21, code: "requirePermission('payment_create', 'create')," }, ref: "E2" },
      { kind: "guard", then: { line: 22, code: "requirePermission('payment_create', 'read')," }, ref: "E2" },
      { kind: "guard", then: { line: 23, code: "requirePermission('chart', 'read')," }, ref: "E2" },
    ] },
  { kind: "pass", layer: "function", title: "ReceiptsService.create", step: "f", loc: { source: "be", path: "be/services/receipts.ts", line: 55 }, code: "async create(req) {", ref: "E3",
    conds: [
      { kind: "throw", when: { line: 84, code: "if (!chart) {" }, then: { line: 85, code: "throw new InvalidParameterError({ reason: '차트 정보가 없습니다.' })" }, message: "차트 정보가 없습니다.", ref: "E4" },
      { kind: "throw", when: { line: 90, code: "if (paid) {" , not: true }, then: { line: 92, code: "throw new Error('x')" }, ref: "E4" },
    ],
    more: 2,
    writes: [
      { table: "수금", op: "insert", columns: ["차트_pk", "수금일자"], when: { line: 720, code: "if (!수금Pk) {" }, line: 723, code: ".insertInto('수금')", ref: "E5" },
      { table: "수리", op: "update" },
    ],
    reads: [{ table: "환자", name: "patients", line: 60, code: ".selectFrom('patients')", ref: "E6" }, { table: "설정" }],
    sends: [{ line: 730, code: "await bus.send(new PutEventsCommand(event))", to: "PutEventsCommand" }] },
];

const cites = (...refs: string[]): AnswerClaim => ({ text: "x", grade: "code", conflict: false, evidence: refs.map((ref) => ({ ref, verify: { literals: [], matched: [], missing: [], ok: true } })) });

describe("AnswerPath — 동작 경로 한 블록", () => {
  it("단계마다 번호 · 누르는 곳/거치는 곳 · 층 · 제목 · 파일:줄 · 코드 줄, 조건과 저장은 그 단계 밑에", () => {
    render(<AnswerPath path={PATH} claims={[]} onOpen={() => {}} chartOpen={false} />);
    const card = screen.getByRole("region", { name: "동작 경로" });
    const steps = within(card).getByRole("list", { name: "동작 경로" }).children;
    expect(steps).toHaveLength(4);
    expect(steps[0]).toHaveTextContent("1누르는 곳화면CheckOut.vuesubmit");
    expect(steps[0]).toHaveTextContent("CheckOut.vue:751await save(payload)");
    expect(steps[1]).toHaveTextContent("거치는 곳요청postReceipt");
    expect(steps[2]).toHaveTextContent("거치는 곳APIPOST /receipts");

    // 조건은 그 조건이 있는 단계에만 — API 의 권한 가드와 서버 함수의 거부가 섞이지 않는다
    const routeConds = within(steps[2] as HTMLElement).getByRole("region", { name: "검사·거부 · POST /receipts" });
    // 조건 없는 연속 가드는 라벨 하나 아래 한 묶음
    expect(within(routeConds).getAllByRole("listitem")).toHaveLength(1);
    expect(within(routeConds).getAllByText("항상 검사")).toHaveLength(1);
    expect(routeConds).toHaveTextContent(":21requirePermission('payment_create', 'create'),");
    expect(routeConds).toHaveTextContent(":23requirePermission('chart', 'read'),");
    const fnConds = within(steps[3] as HTMLElement).getByRole("region", { name: "검사·거부 · ReceiptsService.create" });
    expect(within(fnConds).getAllByRole("listitem")).toHaveLength(2);
    expect(fnConds).toHaveTextContent(":84if (!chart) {");
    expect(fnConds).toHaveTextContent(":85차트 정보가 없습니다.");
    expect(within(fnConds).getAllByRole("listitem")[1]).toHaveTextContent(":90아닐 때if (paid) {");
    // 싣지 않은 조건 수는 머리 수에 들고 아래 한 줄로
    expect(within(fnConds).getByRole("heading")).toHaveTextContent("검사·거부4");
    expect(fnConds).toHaveTextContent("코드에 2개 더");
    expect(within(steps[2] as HTMLElement).queryByRole("region", { name: /검사·거부 · ReceiptsService/ })).toBeNull();

    const writes = within(steps[3] as HTMLElement).getByRole("region", { name: "저장 · ReceiptsService.create" });
    const rows = within(writes).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent(":723수금추가");
    expect(rows[0]).toHaveTextContent("차트_pk, 수금일자");
    expect(rows[0]).toHaveTextContent(":720if (!수금Pk) {");
    // 코드에서 못 읽은 저장은 표와 동작만(줄 번호 없음)
    expect(rows[1]!.textContent).toBe("수리수정");
  });

  it("위치를 누르면 그 줄을 든 근거 서랍(onOpen) — 근거가 없는 위치는 글자만", () => {
    const onOpen = vi.fn();
    render(<AnswerPath path={PATH} claims={[]} onOpen={onOpen} chartOpen={false} />);
    fireEvent.click(screen.getByRole("button", { name: "be/services/receipts.ts:85 코드 보기" }));
    expect(onOpen).toHaveBeenLastCalledWith("E4");
    fireEvent.click(screen.getByRole("button", { name: "be/services/receipts.ts:723 코드 보기" }));
    expect(onOpen).toHaveBeenLastCalledWith("E5");
    fireEvent.click(screen.getByRole("button", { name: "fe/fe/apis/desk.ts:415 코드 보기" }));
    expect(onOpen).toHaveBeenLastCalledWith("E1");
    // 근거 없는 화면 단계는 버튼이 아니다
    expect(screen.queryByRole("button", { name: /CheckOut\.vue:751/ })).toBeNull();
  });

  it("답 문장이 단계(조건·저장 포함)의 근거를 인용했으면 「답 문장 n」으로 펼친다", () => {
    render(<AnswerPath path={PATH} claims={[cites("E4"), cites("E9"), cites("E5")]} renderClaims={(ns) => <p>문장 {ns.join(",")}</p>} onOpen={() => {}} chartOpen={false} />);
    const toggle = screen.getByRole("button", { name: "▸ 답 문장 2" });
    fireEvent.click(toggle);
    expect(screen.getByText("문장 1,3")).toBeInTheDocument();
  });

  it("단계마다 업무 이름(names[ref], 도표와 같은 이름), 읽음 · 밖으로 보냄 구역, 덜어 낸 단계가 있으면 머리 건수 「보이는 수 / 전체」", () => {
    render(<AnswerPath path={PATH} total={9} claims={[]} names={{ E2: "수금 API", E3: "수금 저장 처리" }} onOpen={() => {}} chartOpen={false} />);
    const card = screen.getByRole("region", { name: "동작 경로" });
    expect(within(card).getAllByRole("heading")[0]).toHaveTextContent("동작 경로4 / 전체 9");
    const steps = within(card).getByRole("list", { name: "동작 경로" }).children;
    expect(steps[2]).toHaveTextContent("POST /receipts수금 API");
    expect(steps[3]).toHaveTextContent("ReceiptsService.create수금 저장 처리");
    expect(steps[1]!.querySelector("[data-path-name]")).toBeNull();
    const reads = within(steps[3] as HTMLElement).getByRole("region", { name: "읽음 · ReceiptsService.create" });
    expect(within(reads).getAllByRole("listitem").map((li) => li.textContent)).toEqual([":60환자patients", "설정"]);
    const sends = within(steps[3] as HTMLElement).getByRole("region", { name: "밖으로 보냄 · ReceiptsService.create" });
    expect(sends).toHaveTextContent(":730PutEventsCommandawait bus.send(new PutEventsCommand(event))");
  });

  it("업무 이름이 제목·함수와 띄어쓰기만 다르면 그리지 않는다", () => {
    render(<AnswerPath path={PATH} claims={[]} names={{ E1: "post Receipt", E3: "Receipts Service.create", E2: "수금 API" }} onOpen={() => {}} chartOpen={false} />);
    const steps = within(screen.getByRole("list", { name: "동작 경로" })).getAllByRole("listitem").filter((li) => li.hasAttribute("data-path-step"));
    expect(steps.map((li) => li.querySelector("[data-path-name]")?.textContent ?? null)).toEqual([null, null, "수금 API", null]);
  });

  it("그리지 않은 단계는 경로 끝 접힌 한 줄 「나머지 n단계」 — 보인 수 + n = 전체, 펼치면 함수 이름과 위치(근거 서랍)", () => {
    const onOpen = vi.fn();
    render(<AnswerPath path={PATH} total={6} omitted={[{ func: "findChart", loc: { source: "be", path: "be/services/chart.ts", line: 12 }, ref: "E7" }, { func: "toAmount", loc: { source: "be", path: "be/lib/money.ts" } }]}
      claims={[]} onOpen={onOpen} chartOpen={false} />);
    const toggle = screen.getByRole("button", { name: "▸ 나머지 2단계" });
    expect(screen.queryByRole("list", { name: "나머지 2단계" })).toBeNull();
    fireEvent.click(toggle);
    const list = screen.getByRole("list", { name: "나머지 2단계" });
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["findChartchart.ts:12", "toAmountmoney.ts"]);
    fireEvent.click(within(list).getByRole("button", { name: "be/be/services/chart.ts:12 코드 보기" }));
    expect(onOpen).toHaveBeenCalledWith("E7");
  });

  it("접힌 목록이 상한에 걸려 전체보다 적으면 「외 n」 — 보인 수 + 목록 + 외 n = 전체", () => {
    const omitted = Array.from({ length: 12 }, (_, i) => ({ func: `f${i}`, loc: { source: "be", path: `be/f${i}.ts`, line: i + 1 } }));
    render(<AnswerPath path={PATH} total={20} omitted={omitted} claims={[]} onOpen={() => {}} chartOpen={false} />);
    expect(within(screen.getByRole("region", { name: "동작 경로" })).getAllByRole("heading")[0]).toHaveTextContent("동작 경로4 / 전체 20");
    fireEvent.click(screen.getByRole("button", { name: "▸ 나머지 16단계" }));
    const items = within(screen.getByRole("list", { name: "나머지 16단계" })).getAllByRole("listitem");
    expect(items).toHaveLength(13);
    expect(items[12]).toHaveTextContent(/^외 4$/);
    expect(PATH.length + 12 + 4).toBe(20);
  });

  it("전체 수가 보이는 수와 같거나 없으면 건수만", () => {
    render(<AnswerPath path={PATH} total={4} claims={[]} onOpen={() => {}} chartOpen={false} />);
    expect(within(screen.getByRole("region", { name: "동작 경로" })).getAllByRole("heading")[0]).toHaveTextContent(/^동작 경로4$/);
  });

  it("「답 문장 n」은 문장째로 그려지는 수 — 위 설명에 있는 답(role answer) 문장은 칩만이라 세지 않고, 칩만 남으면 「근거」", () => {
    const answer = (ref: string): AnswerClaim => ({ ...cites(ref), role: "answer" });
    const { unmount } = render(<AnswerPath path={PATH} claims={[answer("E3"), cites("E3"), answer("E1")]} renderClaims={(ns) => <p>문장 {ns.join(",")}</p>} onOpen={() => {}} chartOpen={false} />);
    expect(screen.getByRole("button", { name: "▸ 답 문장 1" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "▸ 근거" }));
    expect(screen.getByText("문장 3")).toBeInTheDocument();
    unmount();
    // 답 문장이 없으면(설명 칸이 없다) 인용한 문장은 다 문장째로
    render(<AnswerPath path={PATH} claims={[cites("E3"), cites("E1")]} renderClaims={(ns) => <p>문장 {ns.join(",")}</p>} onOpen={() => {}} chartOpen={false} />);
    expect(screen.getAllByRole("button", { name: "▸ 답 문장 1" })).toHaveLength(2);
  });

  it("경로가 없으면 칸을 그리지 않는다, 도표 버튼은 onChart 가 있을 때만", () => {
    const { container, rerender } = render(<AnswerPath path={[]} claims={[]} onOpen={() => {}} chartOpen={false} />);
    expect(container).toBeEmptyDOMElement();
    rerender(<AnswerPath path={PATH} claims={[]} onOpen={() => {}} chartOpen={false} onChart={() => {}} />);
    expect(screen.getByRole("button", { name: "도표로 보기" })).toBeInTheDocument();
  });
});

describe("usesBesidePath — 쓰는 곳 표에서 동작 경로가 이미 보이는 것 빼기", () => {
  const groups: UseGroup[] = [
    { kind: "screen", items: [{ name: "수금 패널", biz: true, path: "fe/views/CheckOut.vue" }, { name: "Other", path: "fe/views/Other.vue" }] },
    { kind: "entry", items: [{ name: "desk", path: "fe/apis/desk.ts", ref: "E1" }] },
    { kind: "api", items: [{ name: "수금 API", biz: true, code: "POST /receipts", ref: "E2" }] },
    { kind: "server", items: [{ name: "create", path: "be/services/receipts.ts", ref: "E3" }, { name: "lock", path: "be/services/lock.ts", ref: "E7" }] },
    { kind: "writes", items: [{ name: "수금" }, { name: "로그" }] },
    { kind: "reads", items: [{ name: "차트" }, { name: "환자" }] },
  ];
  it("경로의 화면·요청·API·서버 함수·저장 표·읽는 표는 빠지고, 경로에 없는 화면·함수·표는 남는다", () => {
    const out = usesBesidePath(groups, PATH);
    expect(out.map((g) => [g.kind, g.items.map((i) => i.name)])).toEqual([
      ["screen", ["Other"]],
      ["server", ["lock"]],
      ["writes", ["로그"]],
      ["reads", ["차트"]],
    ]);
  });
  it("경로가 없으면 그대로", () => {
    expect(usesBesidePath(groups, [])).toBe(groups);
  });
  it("조건이 하나라도 있으면 막히는 경우 블록과 겹친다", () => {
    expect(pathHasConds(PATH)).toBe(true);
    // 묶음: 조건 없는 연속 항목만 합치고, 조건 있는 항목은 따로
    const none = { kind: "guard", then: { line: 1, code: "a" } } as const;
    const when = { kind: "throw", when: { line: 2, code: "if (x) {" }, then: { line: 3, code: "throw e" } } as const;
    expect(condGroups([none, none, when, none, when, when]).map((g) => g.length)).toEqual([2, 1, 1, 1, 1]);
    expect(pathHasConds([PATH[1]!])).toBe(false);
  });
});
