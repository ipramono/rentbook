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
// propertyName shows a property's name from config; codes stay for keys, files and sheet tabs.
export const propertyName = (meta: { properties: Property[] } | undefined, code: string) => meta?.properties.find((p) => p.code === code)?.name ?? code;
export type Account = { id: string; label: string; type: string; defaultProperty: string };
export type Meta = {
  entity: string;
  properties: Property[];
  accounts: Account[];
  quarters: string[];
  latest: string;
  aiEnabled: boolean;
};
export type AccountStatus = { id: string; label: string; state: "ok" | "quiet" | "missing" | "none" | "no_activity"; detail: string };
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
  cardMember?: string;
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
export type ReviewList = { quarter: string; filter: string; cards: ReviewCard[]; needs: number; flagged: number; all: number; categories: string[]; closedAt?: string };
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

// downloadContext saves the redacted context pack for a Claude Project. On a
// deny-list problem the server answers 409 with file:line hits instead.
export async function downloadContext(): Promise<void> {
  const m = document.cookie.match(/(?:^|; )rentbook_token=([^;]+)/);
  const res = await fetch("/api/context", { headers: { "X-Rentbook-Token": m ? decodeURIComponent(m[1]) : "" }, credentials: "same-origin" });
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as { error?: string; hits?: string[] };
    throw new ApiError([body.error ?? `HTTP ${res.status}`, body.hits?.length ? `(${body.hits.join(", ")})` : ""].join(" ").trim());
  }
  const name = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "rentbook-context.md";
  const url = URL.createObjectURL(await res.blob());
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export type ExportTotal = { category: string; amount: Money };
export type ExportProperty = { code: string; name: string; partial: boolean; scopeLabel?: string; rows: number; tsv: string; net: Money; totals: ExportTotal[] };
export type LateItem = { belongsTo: string; property: string; date: string; description: string; amount: Money; category: string; source: string };
export type ExportData = {
  quarter: string;
  needsReview: number;
  issues: number;
  closedAt?: string;
  reopenedAt?: string;
  properties: ExportProperty[];
  lateItems: LateItem[];
};

export type RecRow = { key: string; quarter: string; explained?: { note: string; at: string }; date: string; account: string; amount: Money; description: string };
export type RecEntry = { date: string; chargesFrom?: string; chargesTo?: string; kind: "paid_for" | "card_share" | "transfer"; owedBy: string; owedTo: string; amount: Money; note: string; keys: string[]; notDebt?: { note: string; at: string } };
export type RecPair = { a: string; b: string; opening: string; closing: string; settled: boolean; carried: string; new: string; earlier: { quarter: string; text: string }[]; entries: RecEntry[] };
export type Reconcile = {
  quarter: string;
  end: string;
  asOf: string;
  running: boolean;
  matched: number;
  reversed: number;
  paidSince: number;
  open: number;
  needsReview: number;
  staleDays: number;
  nonDesignated: { card: RecRow; paidBy: string; paidOn: string }[];
  unmatchedCard: RecRow[];
  unmatchedChecking: RecRow[];
  pairs: RecPair[];
  unpaid: { account: string; property: string; amount: Money; since: string; stale: boolean }[];
  unpairedTransfers: RecRow[];
};

export type SessionSummary = {
  started: string;
  decisions: { date: string; account: string; description: string; amount: Money; quarter: string; before: string; after: string; note?: string; flag?: string }[];
  rules: string[];
  events: string[];
  openFlags: { quarter: string; date: string; description: string; amount: Money; question: string }[];
  totals: { quarter: string; property: string; category: string; before: Money; after: Money; change: Money }[];
  text: string;
};
