import { describe, expect, it } from "vitest";
import { emptyExtForm, toExternalInput, validateExtForm, type ExtFormValues } from "../collect/extForm";

const form = (patch: Partial<ExtFormValues>): ExtFormValues => ({ ...emptyExtForm(), ...patch });

describe("external source form", () => {
  it("requires name, the kind's required fields and a token", () => {
    expect(validateExtForm(form({ kind: "jira" }))).toEqual({
      name: expect.any(String),
      site: expect.any(String),
      email: expect.any(String),
      projects: expect.any(String),
      token: expect.any(String),
    });
    expect(Object.keys(validateExtForm(form({ kind: "notion", name: "노션", token: "secret" })))).toEqual([]);
  });

  it("checks site URL, email and env var name formats", () => {
    const errors = validateExtForm(form({
      kind: "confluence", name: "위키", secretMode: "envVar", envVar: "1BAD-NAME",
      fields: { site: "company.atlassian.net", email: "nope", spaces: "DEV" },
    }));
    expect(Object.keys(errors).sort()).toEqual(["email", "envVar", "site"]);
  });

  it("builds the API body with lists split, site trimmed and only the chosen secret", () => {
    const input = toExternalInput(form({
      kind: "jira", name: " Jira 회사 ", token: "t0k", envVar: "IGNORED",
      fields: { site: "https://co.atlassian.net/", email: "me@example.com", projects: "SHOP, INS,," },
    }));
    expect(input).toEqual({ kind: "jira", name: "Jira 회사", config: { site: "https://co.atlassian.net", email: "me@example.com", projects: ["SHOP", "INS"] }, token: "t0k" });

    const slack = toExternalInput(form({ kind: "slack", name: "슬랙", secretMode: "envVar", envVar: "SLACK_TOKEN", fields: { channels: "#dev-shop, #incident" } }));
    expect(slack).toEqual({ kind: "slack", name: "슬랙", config: { channels: ["dev-shop", "incident"] }, envVar: "SLACK_TOKEN" });

    const bitbucket = toExternalInput(form({ kind: "bitbucket", name: "bb", token: "x", fields: { workspace: "acme-team" } }));
    expect(bitbucket.config).toEqual({ workspace: "acme-team" });
  });

  it("needs no token for -claude kinds and builds a body without a secret", () => {
    expect(validateExtForm(form({ kind: "jira-claude", name: "지라", fields: { projects: "SHOP" } }))).toEqual({});
    expect(validateExtForm(form({ kind: "jira-claude" }))).toEqual({ name: expect.any(String), projects: expect.any(String) });
    const input = toExternalInput(form({
      kind: "jira-claude", name: "지라", token: "ignored", envVar: "IGNORED",
      fields: { projects: "SHOP, INS", site: "https://co.atlassian.net/", since: "2026-01-01" },
    }));
    expect(input).toEqual({ kind: "jira-claude", name: "지라", config: { projects: ["SHOP", "INS"], site: "https://co.atlassian.net", since: "2026-01-01" } });
    expect(toExternalInput(form({ kind: "slack-claude", name: "슬랙", fields: { channels: "C01, C02" } })).config).toEqual({ channels: ["C01", "C02"] });
    expect(toExternalInput(form({ kind: "confluence-claude", name: "위키", fields: { spaces: "DEV" } })).config).toEqual({ spaces: ["DEV"] });
  });

  it("requires a bad since date to be YYYY-MM-DD", () => {
    expect(validateExtForm(form({ kind: "slack-claude", name: "s", fields: { channels: "C01", since: "어제" } }))).toEqual({ since: expect.any(String) });
  });

  it("notion-claude needs pages or queries, accepting newlines and commas", () => {
    expect(validateExtForm(form({ kind: "notion-claude", name: "노션" }))).toEqual({ pages: expect.any(String) });
    expect(validateExtForm(form({ kind: "notion-claude", name: "노션", fields: { queries: "회고" } }))).toEqual({});
    const input = toExternalInput(form({ kind: "notion-claude", name: "노션", fields: { pages: "abc123\nhttps://www.notion.so/x-1, def456", queries: "회고, 장애" } }));
    expect(input.config).toEqual({ pages: ["abc123", "https://www.notion.so/x-1", "def456"], queries: ["회고", "장애"] });
  });

  it("github takes owner/name repos and a base URL with a token; github-gh needs no token", () => {
    expect(validateExtForm(form({ kind: "github", name: "gh", token: "t", fields: { repos: "acme/api, api" } }))).toEqual({ repos: expect.any(String) });
    expect(validateExtForm(form({ kind: "github", name: "gh", token: "t" }))).toEqual({});
    const input = toExternalInput(form({ kind: "github", name: "gh", secretMode: "envVar", envVar: "GITHUB_TOKEN",
      fields: { repos: "acme/api, acme/web", base_url: "https://ghe.acme.com/" } }));
    expect(input).toEqual({ kind: "github", name: "gh", config: { repos: ["acme/api", "acme/web"], base_url: "https://ghe.acme.com" }, envVar: "GITHUB_TOKEN" });
    expect(validateExtForm(form({ kind: "github-gh", name: "gh" }))).toEqual({ repos: expect.any(String) });
    expect(toExternalInput(form({ kind: "github-gh", name: "gh", token: "ignored", fields: { repos: "acme/api" } }))).toEqual({ kind: "github-gh", name: "gh", config: { repos: ["acme/api"] } });
  });
});
