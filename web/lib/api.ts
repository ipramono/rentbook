// Every API call carries the per-launch token the server set as a cookie
// (SPEC.md §17.3); a page on another origin cannot read it.
function token(): string {
  const m = document.cookie.match(/(?:^|; )rentbook_token=([^;]+)/);
  return m ? decodeURIComponent(m[1]) : "";
}

export class ApiError extends Error {}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("X-Rentbook-Token", token());
  const res = await fetch(`/api${path}`, { ...init, headers, credentials: "same-origin" });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError((body as { error?: string }).error ?? `HTTP ${res.status}`);
  return body as T;
}

export type Property = { code: string; name: string; partial: boolean; scopeLabel?: string };
export type Account = { id: string; label: string; type: string; defaultProperty: string };
export type Meta = {
  entity: string;
  properties: Property[];
  accounts: Account[];
  quarters: string[];
  latest: string;
  aiEnabled: boolean;
};
export type AccountStatus = { id: string; label: string; state: "ok" | "quiet" | "missing" | "none"; detail: string };
export type Status = {
  quarter: string;
  closedAt?: string;
  total: number;
  byProperty: Record<string, number>;
  needsReview: number;
  byReason: Record<string, number>;
  decided: number;
  approximate: number;
  aiApplied: number;
  accounts: AccountStatus[];
};

export type ImportFileResult = {
  name: string;
  accountId?: string;
  accountLabel?: string;
  read: number;
  new: number;
  present: number;
  skipped: number;
  warnings?: string[];
  error?: string;
  needsAccount?: boolean;
  savedAs?: string;
};
export type ImportResult = {
  files: ImportFileResult[];
  summary?: string;
  denyTotal: number;
  denyNew: number;
  denyUpdated: boolean;
};

export function importFiles(files: File[], account?: string): Promise<ImportResult> {
  const body = new FormData();
  files.forEach((f) => body.append("file", f, f.name));
  if (account) body.append("account", account);
  return api<ImportResult>("/import", { method: "POST", body });
}

export type Money = { cents: number; text: string };
export type YearRow = { category: string; quarters: [Money, Money, Money, Money]; total: Money };
export type YearProperty = { code: string; name: string; partial: boolean; scopeLabel?: string; rows: YearRow[]; net: YearRow };
export type YearQuarter = {
  quarter: string;
  state: "empty" | "complete" | "incomplete" | "in_progress" | "closed";
  transactions: number;
  needsReview: number;
  closedAt?: string;
  missingAccounts?: string[];
  quietAccounts?: string[];
};
export type Year = { year: number; years: number[]; quarters: [YearQuarter, YearQuarter, YearQuarter, YearQuarter]; properties: YearProperty[] };

export type ReviewCard = {
  key: string;
  accountId: string;
  account: string;
  date: string;
  amount: Money;
  description: string;
  category: string;
  categorySource: string;
  property: string;
  propertySource: string;
  period: string;
  note?: string;
  reasons: string[];
  detail?: string;
  flag?: string;
  flagged: boolean;
};
export type ReviewList = { quarter: string; filter: string; cards: ReviewCard[]; needs: number; flagged: number; all: number; categories: string[] };
export type Proposal = {
  kind: "category" | "property";
  rule: string;
  match: string;
  account?: string;
  category?: string;
  property?: string;
  matched: number;
  changed: number;
  warning?: string;
};
export type DecisionResult = { card: ReviewCard; proposals: Proposal[]; summary: string };

export function postJSON<T>(path: string, body: unknown, method = "POST"): Promise<T> {
  return api<T>(path, { method, body: JSON.stringify(body), headers: { "Content-Type": "application/json" } });
}

export type Turn = { role: "owner" | "claude"; text: string };
export type AskPreview = { payload: string; copyText?: string; blocked: boolean; blockedAt?: string; aiEnabled: boolean; model: string };
export type AskReply = { reply: string; category: string; property: string; confidence: number; model: string };
