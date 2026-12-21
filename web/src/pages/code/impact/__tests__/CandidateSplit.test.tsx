import { screen } from "@testing-library/react";
import { renderApp } from "@/src/test/api";
import { describe, expect, it } from "vitest";
import { CandidateSplit } from "../CandidateSplit";

const items = [{ id: "a", ok: false }, { id: "b", ok: false }];
const list = (xs: typeof items) => <ul>{xs.map((x) => <li key={x.id}>{x.id}</li>)}</ul>;

describe("CandidateSplit", () => {
  it("says nobody confirmed any yet when not quiet", () => {
    renderApp("/", <CandidateSplit items={items} confirmed={(x) => x.ok} label="규칙" render={list} />);
    expect(screen.getByText(/사람이 확인한 규칙 0개|No 규칙 confirmed/)).toBeInTheDocument();
  });

  it("drops the repeated notice and keeps only the unconfirmed toggle when quiet", () => {
    renderApp("/", <CandidateSplit items={items} confirmed={(x) => x.ok} label="규칙" render={list} quiet />);
    expect(screen.queryByText(/사람이 확인한 규칙 0개|No 규칙 confirmed/)).toBeNull();
    expect(screen.getByRole("button", { expanded: false })).toBeInTheDocument();
  });

  it("still shows confirmed items when quiet", () => {
    renderApp("/", <CandidateSplit items={[{ id: "c", ok: true }, ...items]} confirmed={(x) => x.ok} label="규칙" render={list} quiet />);
    expect(screen.getByText("c")).toBeInTheDocument();
  });
});
