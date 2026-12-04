import { AlertTriangle, ArrowRight, Check } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardTitle } from "@/components/ui/card";
import { api, postJSON, propertyName, type Meta, type RecEntry, type RecRow, type Reconcile } from "@/lib/api";
import { cn } from "@/lib/utils";

const kindLabel: Record<string, string> = { paid_for: "paid for", card_share: "card share", transfer: "transfer" };

function Item({ r, extra, onChanged }: { r: RecRow; extra?: React.ReactNode; onChanged: () => void }) {
  const [writing, setWriting] = React.useState(false);
  const [note, setNote] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const save = async () => {
    setBusy(true);
    setError(undefined);
    try {
      await postJSON("/reconcile/explain", { key: r.key, note });
      setWriting(false);
      setNote("");
      onChanged();
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  const undo = async () => {
    setBusy(true);
    try {
      await api(`/reconcile/explain/${encodeURIComponent(r.key)}`, { method: "DELETE" });
      onChanged();
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  return (
    <tr className={cn("border-t border-border align-top", r.explained && "text-muted-foreground")}>
      <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{r.date}</td>
      <td className="whitespace-nowrap py-1.5 pr-3 text-muted-foreground">{r.account}</td>
      <td className="py-1.5 pr-3">
        <div className="font-mono text-xs">{r.description}</div>
        {extra && <div className="text-xs text-muted-foreground">{extra}</div>}
        {r.explained && (
          <div className="mt-0.5 text-xs">
            <Badge tone="ok">explained</Badge> {r.explained.note} <span className="opacity-70">({r.explained.at})</span>
          </div>
        )}
        {writing && (
          <div className="mt-1 flex flex-wrap items-center gap-2">
            <input
              autoFocus
              aria-label="Why is this fine?"
              placeholder="Why is this fine? e.g. paid from Fidelity, not imported"
              maxLength={300}
              className="w-96 max-w-full rounded-md border border-border bg-background px-2 py-1 text-xs"
              value={note}
              onChange={(e) => setNote(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && note.trim()) void save();
                if (e.key === "Escape") setWriting(false);
              }}
            />
            <Button size="sm" onClick={() => void save()} disabled={busy || !note.trim()}>
              Save
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setWriting(false)}>
              Cancel
            </Button>
          </div>
        )}
        {error && <div className="text-xs text-warn">{error}</div>}
      </td>
      <td className={cn("whitespace-nowrap py-1.5 pr-3 text-right tabular-nums", r.amount.cents > 0 && !r.explained && "text-ok")}>{r.amount.text}</td>
      <td className="whitespace-nowrap py-1.5 text-right text-xs">
        <Link href={{ pathname: "/review/", query: { q: r.quarter, f: "all", k: r.key, v: "cards" } }} className="text-primary underline">
          Open in Review
        </Link>
        {r.explained ? (
          <button className="ml-3 text-muted-foreground underline hover:text-foreground" onClick={() => void undo()} disabled={busy}>
            Undo
          </button>
        ) : (
          !writing && (
            <button className="ml-3 text-primary underline" onClick={() => setWriting(true)}>
              Mark as explained
            </button>
          )
        )}
      </td>
    </tr>
  );
}

function Check1({ title, hint, rows, extra, onChanged }: { title: string; hint: string; rows: RecRow[]; extra?: (r: RecRow) => React.ReactNode; onChanged: () => void }) {
  const open = rows.filter((r) => !r.explained);
  const done = rows.filter((r) => r.explained);
  return (
    <div className="border-t border-border pt-3 first:border-t-0 first:pt-0">
      <p className="flex items-center gap-2 font-medium">
        {open.length === 0 ? <Check className="h-4 w-4 text-ok" /> : <AlertTriangle className="h-4 w-4 text-warn" />}
        {title}
        <span className="font-normal text-muted-foreground">
          ({open.length}
          {done.length > 0 ? `, ${done.length} explained` : ""})
        </span>
      </p>
      {open.length > 0 && <p className="text-xs text-muted-foreground">{hint}</p>}
      {rows.length > 0 && (
        <table className="mt-2 w-full text-sm">
          <tbody>
            {[...open, ...done].map((r) => (
              <Item key={r.key} r={r} extra={extra?.(r)} onChanged={onChanged} />
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

// EntryRow is one who-owes-whom line. A transfer between two properties can
// be marked "not a debt" (e.g. a reused account swept of a sold property's
// cash): it stays listed, struck through, and counts toward no balance.
function EntryRow({ e, quarter, meta, onChanged }: { e: RecEntry; quarter: string; meta?: Meta; onChanged: () => void }) {
  const [writing, setWriting] = React.useState(false);
  const [note, setNote] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError(undefined);
    try {
      await f();
      setWriting(false);
      setNote("");
      onChanged();
    } catch (err) {
      setError(String((err as Error).message));
    } finally {
      setBusy(false);
    }
  };
  const save = () => run(() => postJSON("/reconcile/explain", { key: e.keys[0], note }));
  const undo = () => run(() => Promise.all(e.keys.map((k) => api(`/reconcile/explain/${encodeURIComponent(k)}`, { method: "DELETE" }))));
  return (
    <tr className={cn("border-t border-border align-top", e.notDebt && "text-muted-foreground")}>
      <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{e.date}</td>
      <td className="py-1.5 pr-3">
        <Badge>{kindLabel[e.kind] ?? e.kind}</Badge>
      </td>
      <td className="py-1.5 pr-3">
        <span className={cn(e.notDebt && "line-through")}>
          <span className="font-medium">{propertyName(meta, e.owedBy)}</span> owes <span className="font-medium">{propertyName(meta, e.owedTo)}</span>
        </span>
        <div className="text-xs text-muted-foreground">
          {e.note}
          {e.chargesFrom && ` · charges from ${e.chargesFrom === e.chargesTo ? e.chargesFrom : `${e.chargesFrom} to ${e.chargesTo}`}, paid ${e.date}`}
        </div>
        {e.notDebt && (
          <div className="mt-0.5 text-xs">
            <Badge tone="ok">not a debt</Badge> {e.notDebt.note} <span className="opacity-70">({e.notDebt.at})</span>
          </div>
        )}
        {writing && (
          <div className="mt-1 flex flex-wrap items-center gap-2">
            <input
              autoFocus
              aria-label="Why isn't this a debt?"
              placeholder="Why isn't this a debt? e.g. swept a sold property's cash"
              maxLength={300}
              className="w-96 max-w-full rounded-md border border-border bg-background px-2 py-1 text-xs"
              value={note}
              onChange={(ev) => setNote(ev.target.value)}
              onKeyDown={(ev) => {
                if (ev.key === "Enter" && note.trim()) void save();
                if (ev.key === "Escape") setWriting(false);
              }}
            />
            <Button size="sm" onClick={() => void save()} disabled={busy || !note.trim()}>
              Save
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setWriting(false)}>
              Cancel
            </Button>
          </div>
        )}
        {error && <div className="text-xs text-warn">{error}</div>}
      </td>
      <td className={cn("whitespace-nowrap py-1.5 text-right tabular-nums", e.notDebt && "line-through")}>{e.amount.text}</td>
      <td className="whitespace-nowrap py-1.5 pl-3 text-right text-xs">
        <Link
          href={{ pathname: "/review/", query: { q: quarter, f: "all", v: "table", keys: e.keys.join(",") } }}
          className="text-primary underline"
          title="Open the transactions behind this entry, whatever quarter they're in"
        >
          Show {e.keys.length === 1 ? "row" : `${e.keys.length} rows`}
        </Link>
        {e.kind === "transfer" &&
          (e.notDebt ? (
            <button className="ml-3 text-muted-foreground underline hover:text-foreground" onClick={() => void undo()} disabled={busy}>
              Undo
            </button>
          ) : (
            !writing && (
              <button className="ml-3 text-primary underline" onClick={() => setWriting(true)} title="This transfer didn't create a debt between the properties">
                Not a debt
              </button>
            )
          ))}
      </td>
    </tr>
  );
}

export default function ReconcilePage() {
  const router = useRouter();
  const [meta, setMeta] = React.useState<Meta>();
  const [data, setData] = React.useState<Reconcile>();
  const [error, setError] = React.useState<string>();
  const quarter = (router.query.q as string | undefined) ?? meta?.latest;

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);
  const load = React.useCallback(() => {
    if (!quarter) return;
    api<Reconcile>(`/reconcile?quarter=${encodeURIComponent(quarter)}`).then(setData, (e) => setError(String(e.message)));
  }, [quarter]);
  React.useEffect(() => {
    if (router.isReady) load();
  }, [router.isReady, load]);

  const d = data && data.quarter === quarter ? data : undefined;
  const toCheck = d ? d.open : 0;
  const owing = d ? d.pairs.filter((p) => !p.settled) : [];

  return (
    <Layout entity={meta?.entity}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold">Reconcile</h1>
        {meta && (
          <select
            aria-label="Quarter"
            className="rounded-md border border-border bg-background px-2 py-1 text-sm"
            value={quarter}
            onChange={(e) => router.push({ query: { q: e.target.value } })}
          >
            {meta.quarters.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
        <span className="text-sm text-muted-foreground">view only{d ? ` · ${d.running ? `as of today, ${d.asOf} (quarter still running)` : `as of ${d.end}`}` : ""}</span>
      </div>
      {error && <p className="mb-4 text-sm text-warn">{error}</p>}
      {d && d.needsReview > 0 && (
        <p className="mb-4 text-sm text-warn">
          {d.needsReview} row{d.needsReview === 1 ? "" : "s"} still need review; their categories can change the matching.{" "}
          <Link href={{ pathname: "/review/", query: { q: d.quarter } }} className="underline">
            Go to Review
          </Link>
        </p>
      )}

      {d && (
        <>
          <div className="mb-6 grid gap-4 md:grid-cols-3">
            <Card>
              <CardTitle>Card payments matched</CardTitle>
              <p className="mt-1 text-2xl font-semibold tabular-nums">{d.matched}</p>
              <p className="text-xs text-muted-foreground">card-side payments paired with the checking payment that funded them</p>
              {d.reversed > 0 && (
                <p className="mt-1 text-xs text-muted-foreground">
                  {d.reversed} cancelled or returned payment{d.reversed === 1 ? "" : "s"} set aside (each nets to zero with its reversal)
                </p>
              )}
            </Card>
            <Card>
              <CardTitle>Who owes whom {d.running ? "now" : "at quarter end"}</CardTitle>
              {owing.length === 0 ? (
                <p className="mt-1 flex items-center gap-2 text-lg font-medium">
                  <Check className="h-5 w-5 text-ok" /> all settled
                </p>
              ) : (
                owing.map((p) => (
                  <p key={p.a + p.b} className="mt-1 text-lg font-medium">
                    {p.closing}
                  </p>
                ))
              )}
            </Card>
            <Card>
              <CardTitle>Things to check</CardTitle>
              <p className={cn("mt-1 text-2xl font-semibold tabular-nums", toCheck > 0 && "text-warn")}>{toCheck}</p>
              <p className="text-xs text-muted-foreground">this quarter only, not counting items you marked as explained (plus stale card shares)</p>
            </Card>
          </div>

          <h2 className="text-lg font-semibold">Who owes whom</h2>
          <p className="mb-2 text-sm text-muted-foreground">
            A <span className="font-medium text-foreground">running balance</span> since the books start: what was still owed before {d.quarter} carries into it until it&apos;s paid back (for example with a transfer between the two checking accounts).
          </p>
          {d.pairs.length === 0 && <p className="mb-6 text-sm text-muted-foreground">Nothing owed between properties.</p>}
          <div className="mb-8 grid gap-4">
            {d.pairs.map((p) => (
              <Card key={p.a + p.b}>
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <h3 className="font-medium">
                    {propertyName(meta, p.a)} <span className="text-muted-foreground">/</span> {propertyName(meta, p.b)}
                  </h3>
                  <span className={cn("text-lg font-semibold", p.settled ? "text-ok" : "text-foreground")}>{p.settled ? "settled" : p.closing}</span>
                </div>
                <div className="mt-2 grid gap-1 text-sm sm:grid-cols-[12rem_1fr]">
                  <span className="text-muted-foreground">Carried from earlier</span>
                  <span>
                    {p.carried}
                    {p.earlier.length > 0 && (
                      <span className="text-muted-foreground">
                        {" "}
                        (from {p.earlier.map((o) => `${o.quarter.slice(4)}: ${o.text}`).join("; ")})
                      </span>
                    )}
                  </span>
                  <span className="text-muted-foreground">New in {d.quarter}</span>
                  <span>{p.entries.length === 0 ? "nothing" : p.new}</span>
                  <span className="text-muted-foreground">{d.running ? "Balance now" : "Balance at quarter end"}</span>
                  <span className="font-medium">
                    {p.carried} <ArrowRight className="inline h-3 w-3" /> {p.closing}
                  </span>
                </div>
                {p.entries.length === 0 ? (
                  <p className="mt-2 text-sm text-muted-foreground">No new entries this quarter.</p>
                ) : (
                  <table className="mt-2 w-full text-sm">
                    <tbody>
                      {p.entries.map((e, i) => (
                        <EntryRow key={i} e={e} quarter={d.quarter} meta={meta} onChanged={load} />
                      ))}
                    </tbody>
                  </table>
                )}
              </Card>
            ))}
          </div>

          <h2 className="text-lg font-semibold">Unpaid card shares</h2>
          <p className="mb-2 text-sm text-muted-foreground">
            {d.running ? (
              <>
                Also a <span className="font-medium text-foreground">running</span> list: any card charge still unpaid today, however old.
              </>
            ) : (
              <>Card charges unpaid at {d.end} that are still unpaid today, however old.</>
            )}
          </p>
          <Card className="mb-8">
            {d.unpaid.length === 0 ? (
              <p className="flex items-center gap-2 text-sm">
                <Check className="h-4 w-4 text-ok" /> Every card charge is paid.
              </p>
            ) : null}
            {d.paidSince > 0 && (
              <p className={cn("text-sm text-muted-foreground", d.unpaid.length > 0 && "mb-2")}>
                {d.paidSince} card share{d.paidSince === 1 ? " was" : "s were"} unpaid at quarter end and {d.paidSince === 1 ? "has" : "have"} been paid since.
              </p>
            )}
            {d.unpaid.length === 0 ? null : (
              <table className="w-full text-sm">
                <tbody>
                  {d.unpaid.map((u, i) => (
                    <tr key={i} className="border-t border-border first:border-t-0">
                      <td className="py-1.5 pr-3">{u.account}</td>
                      <td className="py-1.5 pr-3 font-medium">{propertyName(meta, u.property)}</td>
                      <td className="py-1.5 pr-3 text-muted-foreground">unpaid since {u.since}</td>
                      <td className="py-1.5 pr-3">{u.stale && <Badge tone="warn">over {d.staleDays} days: payment missing?</Badge>}</td>
                      <td className="py-1.5 text-right tabular-nums">{u.amount.text}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>

          <h2 className="text-lg font-semibold">To check</h2>
          <p className="mb-2 text-sm text-muted-foreground">
            <span className="font-medium text-foreground">This quarter only</span>: rows booked in {d.quarter}.
          </p>
          <Card className="space-y-3">
            <Check1
              title="Paid from an account not set up to pay that card"
              hint="Fine if intended (a mispayment); it creates a who-owes-whom entry."
              rows={d.nonDesignated.map((n) => n.card)}
              extra={(r) => {
                const n = d.nonDesignated.find((x) => x.card.key === r.key);
                return n ? `paid by ${n.paidBy} on ${n.paidOn}` : null;
              }}
              onChanged={load}
            />
            <Check1 title="Card payments with no matching checking payment" hint="Is a checking export missing, or was it paid from an account rentbook doesn't import?" rows={d.unmatchedCard} onChanged={load} />
            <Check1 title="Checking payments with no matching card payment" hint="Is a card export missing, or is the row not really a card payment?" rows={d.unmatchedChecking} onChanged={load} />
            <Check1 title="Transfers with no matching other side" hint="The other account may not be imported, or the row isn't a transfer between properties." rows={d.unpairedTransfers} onChanged={load} />
          </Card>
        </>
      )}
    </Layout>
  );
}
