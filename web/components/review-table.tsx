import { Flag, Sparkles } from "lucide-react";
import * as React from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { postJSON, type DecisionResult, type Property, type ReviewCard } from "@/lib/api";
import { reasonLabel } from "@/lib/labels";
import { cn } from "@/lib/utils";

const postingMonth = (date: string) => `${date.slice(6, 10)}-${date.slice(0, 2)}`;
const monthNames = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const monthLabel = (ym: string) => `${monthNames[Number(ym.slice(5, 7)) - 1]} ${ym.slice(0, 4)}`;
// The months a row can be booked in: six before the posting month to two after.
function monthChoices(posted: string, current: string): string[] {
  const y = Number(posted.slice(0, 4));
  const m = Number(posted.slice(5, 7));
  const out: string[] = [];
  for (let d = -6; d <= 2; d++) {
    const t = new Date(Date.UTC(y, m - 1 + d, 1));
    out.push(`${t.getUTCFullYear()}-${String(t.getUTCMonth() + 1).padStart(2, "0")}`);
  }
  if (current && !out.includes(current)) out.push(current);
  return out.sort();
}
type SortKey = "date" | "amount" | "category" | "property" | "account";

// The whole quarter as one table. Category and property save on change (as a
// decision, keeping the row's month and note); the description opens the card.
export function ReviewTable({
  cards,
  categories,
  properties,
  onSaved,
  onOpen,
  readOnly = false,
}: {
  cards: ReviewCard[];
  categories: string[];
  properties: Property[];
  onSaved: (before: ReviewCard, after: ReviewCard) => void;
  onOpen: (index: number) => void;
  readOnly?: boolean;
}) {
  const [search, setSearch] = React.useState("");
  const [sort, setSort] = React.useState<{ key: SortKey; desc: boolean }>({ key: "date", desc: false });
  const [saving, setSaving] = React.useState<string>();
  const [error, setError] = React.useState<string>();
  const [ticked, setPicked] = React.useState<Set<string>>(new Set());
  // Only rows still listed count (the filter or quarter may have changed).
  const picked = React.useMemo(() => {
    const keys = new Set(cards.map((c) => c.key));
    return new Set([...ticked].filter((k) => keys.has(k)));
  }, [ticked, cards]);
  const [bulk, setBulk] = React.useState({ category: "", property: "" });
  const [bulkBusy, setBulkBusy] = React.useState(false);

  const rows = React.useMemo(() => {
    const nameOf = (code: string) => properties.find((p) => p.code === code)?.name ?? code;
    const s = search.trim().toLowerCase();
    const list = cards
      .map((c, i) => ({ c, i }))
      .filter(({ c }) => !s || [c.description, c.category, c.property, nameOf(c.property), c.account, c.amount.text, c.note ?? ""].some((x) => x.toLowerCase().includes(s)));
    const val = (c: ReviewCard): string | number => {
      switch (sort.key) {
        case "date":
          return c.date.slice(6, 10) + c.date.slice(0, 2) + c.date.slice(3, 5);
        case "amount":
          return c.amount.cents;
        case "category":
          return c.category;
        case "property":
          return nameOf(c.property);
        default:
          return c.account;
      }
    };
    list.sort((a, b) => {
      const x = val(a.c), y = val(b.c);
      const r = x < y ? -1 : x > y ? 1 : a.i - b.i;
      return sort.desc ? -r : r;
    });
    return list;
  }, [cards, search, sort, properties]);

  const save = async (c: ReviewCard, change: { category?: string; property?: string; period?: string }) => {
    const category = change.category ?? c.category;
    const property = change.property ?? c.property;
    const period = change.period ?? c.period;
    if (!category) return;
    setSaving(c.key);
    setError(undefined);
    try {
      const res = await postJSON<DecisionResult>("/decisions", {
        key: c.key,
        category,
        property,
        period: period === postingMonth(c.date) ? "" : period,
        note: c.note ?? "",
      });
      onSaved(c, res.card);
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setSaving(undefined);
    }
  };

  const total = rows.reduce((s, { c }) => s + c.amount.cents, 0);
  const visible = rows.map(({ c }) => c.key);
  const allPicked = visible.length > 0 && visible.every((k) => picked.has(k));
  const toggle = (k: string) =>
    setPicked((p) => {
      const n = new Set(p);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });
  const toggleAll = () => setPicked(allPicked ? new Set() : new Set(visible));
  const applyBulk = async () => {
    if (!bulk.category || !bulk.property || picked.size === 0) return;
    setBulkBusy(true);
    setError(undefined);
    try {
      const res = await postJSON<{ cards: ReviewCard[] }>("/decisions/bulk", { keys: [...picked], category: bulk.category, property: bulk.property });
      const before = new Map(cards.map((c) => [c.key, c]));
      for (const after of res.cards) {
        const b = before.get(after.key);
        if (b) onSaved(b, after);
      }
      setPicked(new Set());
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBulkBusy(false);
    }
  };
  const head = (key: SortKey, label: string, cls = "") => (
    <th className={cn("cursor-pointer select-none px-2 py-2 font-medium hover:text-foreground", cls)} onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : false }))}>
      {label}
      {sort.key === key ? (sort.desc ? " ↓" : " ↑") : ""}
    </th>
  );
  const select = "w-full rounded border border-border bg-background px-1 py-0.5 text-sm disabled:opacity-50";

  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-3 text-sm">
        <input
          aria-label="Search rows"
          placeholder="Search description, category, amount…"
          className="w-80 rounded-md border border-border bg-background px-2 py-1"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <span className="text-muted-foreground">
          {rows.length} row{rows.length === 1 ? "" : "s"} · net {(total < 0 ? "-$" : "$") + (Math.abs(total) / 100).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}
        </span>
        {error && <span className="text-warn">{error}</span>}
      </div>
      {picked.size > 0 && !readOnly && (
        <div className="sticky top-0 z-10 mb-2 flex flex-wrap items-center gap-2 rounded-lg border border-primary/40 bg-background p-2 text-sm shadow-sm">
          <span className="font-medium">
            {picked.size} row{picked.size === 1 ? "" : "s"} ticked
          </span>
          <span className="text-muted-foreground">set</span>
          <select aria-label="Category for ticked rows" className="rounded border border-border bg-background px-1 py-0.5" value={bulk.category} onChange={(e) => setBulk({ ...bulk, category: e.target.value })}>
            <option value="">category…</option>
            {categories.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
          <select aria-label="Property for ticked rows" className="rounded border border-border bg-background px-1 py-0.5" value={bulk.property} onChange={(e) => setBulk({ ...bulk, property: e.target.value })}>
            <option value="">property…</option>
            {properties.map((p) => (
              <option key={p.code} value={p.code}>
                {p.name}
              </option>
            ))}
          </select>
          <Button size="sm" onClick={() => void applyBulk()} disabled={bulkBusy || !bulk.category || !bulk.property}>
            {bulkBusy ? "Saving…" : `Apply to ${picked.size} row${picked.size === 1 ? "" : "s"}`}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setPicked(new Set())}>
            Clear
          </Button>
          <span className="text-xs text-muted-foreground">Each row keeps its own month and note.</span>
        </div>
      )}
      <div className="overflow-x-auto rounded-lg border border-border">
        <table className="w-full text-sm">
          <thead className="bg-muted/50 text-left text-muted-foreground">
            <tr>
              <th className="w-8 px-2 py-2">
                <input type="checkbox" aria-label="Tick all shown rows" checked={allPicked} onChange={toggleAll} disabled={readOnly} />
              </th>
              {head("date", "Date", "w-24")}
              {head("account", "Account", "w-32")}
              <th className="px-2 py-2 font-medium">Description</th>
              {head("amount", "Amount", "w-28 text-right")}
              {head("category", "Category", "w-52")}
              {head("property", "Property", "w-32")}
              <th className="w-28 px-2 py-2 font-medium" title="The month this row is booked in (· marks the month it posted). Change it to move an expense to another month or quarter; the bank date stays.">
                Month
              </th>
              <th className="w-40 px-2 py-2 font-medium">Status</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ c, i }) => (
              <tr key={c.key} className={cn("border-t border-border align-top", c.reasons.length > 0 && "bg-warn/5", picked.has(c.key) && "bg-primary/5")}>
                <td className="px-2 py-1.5">
                  <input type="checkbox" aria-label="Tick row" checked={picked.has(c.key)} onChange={() => toggle(c.key)} disabled={readOnly} />
                </td>
                <td className="whitespace-nowrap px-2 py-1.5 tabular-nums">{c.date}</td>
                <td className="whitespace-nowrap px-2 py-1.5 text-muted-foreground">
                  {c.account}
                  {c.cardMember && <div className="text-xs" title="Card member (alias from config)">card: {c.cardMember}</div>}
                </td>
                <td className="px-2 py-1.5">
                  <button className="text-left font-mono text-xs hover:underline" title="Open as a card" onClick={() => onOpen(i)}>
                    {c.description}
                  </button>
                  {c.note && <div className="text-xs text-muted-foreground">{c.note}</div>}
                </td>
                <td className={cn("whitespace-nowrap px-2 py-1.5 text-right tabular-nums", c.amount.cents > 0 && "text-ok")}>{c.amount.text}</td>
                <td className="px-2 py-1">
                  <select aria-label="Category" className={select} value={c.category} disabled={readOnly || saving === c.key} onChange={(e) => void save(c, { category: e.target.value })}>
                    {!c.category && <option value="">(pick)</option>}
                    {!categories.includes(c.category) && c.category && <option>{c.category}</option>}
                    {categories.map((x) => (
                      <option key={x}>{x}</option>
                    ))}
                  </select>
                </td>
                <td className="px-2 py-1">
                  <select aria-label="Property" className={select} value={c.property} disabled={readOnly || saving === c.key || !c.category} onChange={(e) => void save(c, { property: e.target.value })}>
                    {!c.property && <option value="">(pick)</option>}
                    {properties.map((p) => (
                      <option key={p.code} value={p.code}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </td>
                <td className="px-2 py-1">
                  <select
                    aria-label="Month"
                    className={cn(select, c.period !== postingMonth(c.date) && "border-primary font-medium text-primary")}
                    value={c.period}
                    disabled={readOnly || saving === c.key || !c.category}
                    title={c.period !== postingMonth(c.date) ? `Posted ${monthLabel(postingMonth(c.date))}, booked ${monthLabel(c.period)}` : "Booked in the month it posted"}
                    onChange={(e) => void save(c, { period: e.target.value })}
                  >
                    {monthChoices(postingMonth(c.date), c.period).map((ym) => (
                      <option key={ym} value={ym}>
                        {monthLabel(ym)}
                        {ym === postingMonth(c.date) ? " ·" : ""}
                      </option>
                    ))}
                  </select>
                </td>
                <td className="px-2 py-1.5">
                  <div className="flex flex-wrap gap-1">
                    {c.reasons.map((r) => (
                      <Badge key={r} tone="warn">
                        {reasonLabel[r] ?? r}
                      </Badge>
                    ))}
                    {c.reasons.length === 0 && c.categorySource === "decision" && <Badge tone="ok">decided</Badge>}
                    {c.categorySource.startsWith("ai") && (
                      <Badge>
                        <Sparkles className="mr-1 h-3 w-3" />
                        AI
                      </Badge>
                    )}
                    {c.flagged && (
                      <Badge>
                        <Flag className="mr-1 h-3 w-3" />
                        call
                      </Badge>
                    )}
                    {saving === c.key && <span className="text-xs text-muted-foreground">saving…</span>}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
