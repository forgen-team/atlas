/** Response shapes of internal/http/workspaces.go (and the external-source endpoints being added). */
export interface Workspace {
  id: string;
  name: string;
  dbFile: string;
  createdAt: string;
}

export type SourceKind = "git" | "bitbucket" | "github" | "github-gh" | "jira" | "confluence" | "notion" | "slack";

/** A row of sources. git rows have path; external rows have the status fields (optional until the API adds them). */
export interface Source {
  id: string;
  workspaceId: string;
  name: string;
  kind?: SourceKind;
  path?: string;
  origin?: string;
  /** git: 기준 브랜치(변경 기록). 없으면 기록하지 않는다 */
  base?: string;
  enabled: boolean;
  cursor?: string | null;
  lastOkAt?: string | null;
  lastError?: string | null;
}

export type JobState = "queued" | "running" | "done" | "failed";

export interface Job {
  id: string;
  kind: string;
  workspaceId?: string;
  state: JobState;
  attempts: number;
  lastError?: string;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  input: unknown;
  result?: unknown;
}

/** POST …/sources/{id}/test (connector.Scope). */
export interface SourceScope {
  account: string;
  granted?: string[];
  warnings?: string[];
  items: number;
}

export type ExternalKind =
  | "bitbucket" | "github" | "jira" | "confluence" | "slack" | "notion"
  | "jira-claude" | "confluence-claude" | "slack-claude" | "notion-claude" | "bitbucket-claude" | "github-gh";

/** POST …/sources/ext body: the secret goes as token (stored by the server) or envVar (read at pull time). `-claude` kinds and github-gh send neither. */
export interface ExternalSourceInput {
  kind: ExternalKind;
  name: string;
  config: Record<string, unknown>;
  token?: string;
  envVar?: string;
}
