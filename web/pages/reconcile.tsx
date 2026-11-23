import { AlertTriangle, ArrowRight, Check } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Card, CardTitle } from "@/components/ui/card";
import { api, type Meta, type RecRow, type Reconcile } from "@/lib/api";
import { cn } from "@/lib/utils";

const kindLabel: Record<string, string> = { paid_for: "paid for", card_share: "card share", transfer: "transfer" };

function Rows({ rows, extra }: { rows: RecRow[]; extra?: (i: number) => React.ReactNode }) {
  return (
    <table className="mt-2 w-full text-sm">
      <tbody>
        {rows.map((r, i) => (
          <tr key={r.key} className="border-t border-border align-top">
            <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{r.date}</td>
            <td className="whitespace-nowrap py-1.5 pr-3 text-muted-foreground">{r.account}</td>
            <td className="py-1.5 pr-3 font-mono text-xs">
              {r.description}
              {extra && <div className="font-sans text-muted-foreground">{extra(i)}</div>}
            </td>
            <td className={cn("whitespace-nowrap py-1.5 text-right tabular-nums", r.amount.cents > 0 && "text-ok")}>{r.amount.text}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function Check1({ title, hint, rows, extra }: { title: string; hint: string; rows: RecRow[]; extra?: (i: number) => React.ReactNode }) {
  return (
    <div className="border-t border-border pt-3 first:border-t-0 first:pt-0">
      <p className="flex items-center gap-2 font-medium">
        {rows.length === 0 ? <Check className="h-4 w-4 text-ok" /> : <AlertTriangle className="h-4 w-4 text-warn" />}
        {title}
        <span className="font-normal text-muted-foreground">({rows.length})</span>
      </p>
      {rows.length > 0 && (
        <>
          <p className="text-xs text-muted-foreground">{hint}</p>
          <Rows rows={rows} extra={extra} />
        </>
      )}
    </div>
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
  React.useEffect(() => {
    if (!router.isReady || !quarter) return;
    api<Reconcile>(`/reconcile?quarter=${encodeURIComponent(quarter)}`).then(setData, (e) => setError(String(e.message)));
  }, [router.isReady, quarter]);

  const d = data && data.quarter === quarter ? data : undefined;
  const toCheck = d ? d.nonDesignated.length + d.unmatchedCard.length + d.unmatchedChecking.length + d.unpairedTransfers.length + d.unpaid.filter((u) => u.stale).length : 0;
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
              <p className="text-xs text-muted-foreground">this quarter only: unmatched payments, other-account payers, lone transfers, plus stale card shares</p>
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
                    {p.a} <span className="text-muted-foreground">/</span> {p.b}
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
                        <tr key={i} className="border-t border-border">
                          <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{e.date}</td>
                          <td className="py-1.5 pr-3">
                            <Badge>{kindLabel[e.kind] ?? e.kind}</Badge>
                          </td>
                          <td className="py-1.5 pr-3">
                            <span className="font-medium">{e.owedBy}</span> owes <span className="font-medium">{e.owedTo}</span>
                            <div className="text-xs text-muted-foreground">
                              {e.note}
                              {e.chargesFrom && ` · charges from ${e.chargesFrom === e.chargesTo ? e.chargesFrom : `${e.chargesFrom} to ${e.chargesTo}`}, paid ${e.date}`}
                            </div>
                          </td>
                          <td className="whitespace-nowrap py-1.5 text-right tabular-nums">{e.amount.text}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </Card>
            ))}
          </div>

          <h2 className="text-lg font-semibold">Unpaid card shares</h2>
          <p className="mb-2 text-sm text-muted-foreground">
            Also a <span className="font-medium text-foreground">running</span> list: any card charge still unpaid {d.running ? "today" : `at ${d.end}`}, however old.
          </p>
          <Card className="mb-8">
            {d.unpaid.length === 0 ? (
              <p className="flex items-center gap-2 text-sm">
                <Check className="h-4 w-4 text-ok" /> Every card charge is paid.
              </p>
            ) : (
              <table className="w-full text-sm">
                <tbody>
                  {d.unpaid.map((u, i) => (
                    <tr key={i} className="border-t border-border first:border-t-0">
                      <td className="py-1.5 pr-3">{u.account}</td>
                      <td className="py-1.5 pr-3 font-medium">{u.property}</td>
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
              extra={(i) => `paid by ${d.nonDesignated[i].paidBy} on ${d.nonDesignated[i].paidOn}`}
            />
            <Check1 title="Card payments with no matching checking payment" hint="Is a checking export missing, or was it paid from an account rentbook doesn't import?" rows={d.unmatchedCard} />
            <Check1 title="Checking payments with no matching card payment" hint="Is a card export missing, or is the row not really a card payment?" rows={d.unmatchedChecking} />
            <Check1 title="Transfers with no matching other side" hint="The other account may not be imported, or the row isn't a transfer between properties." rows={d.unpairedTransfers} />
          </Card>
        </>
      )}
    </Layout>
  );
}
