import { AlertTriangle, CheckCircle2, Lock } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Card, CardTitle } from "@/components/ui/card";
import { api, type Meta, type Status } from "@/lib/api";
import { reasonLabel } from "@/lib/labels";

export default function Overview() {
  const router = useRouter();
  const [meta, setMeta] = React.useState<Meta>();
  const [loaded, setLoaded] = React.useState<Status>();
  const [error, setError] = React.useState<string>();
  const quarter = (router.query.q as string | undefined) ?? meta?.latest;
  // Only show data for the quarter currently selected.
  const status = loaded?.quarter === quarter ? loaded : undefined;

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);
  React.useEffect(() => {
    if (!router.isReady || !quarter) return;
    api<Status>(`/status?quarter=${encodeURIComponent(quarter)}`).then(setLoaded, (e) => setError(String(e.message)));
  }, [router.isReady, quarter]);

  return (
    <Layout entity={meta?.entity}>
      <div className="mb-6 flex items-center gap-4">
        <h1 className="text-2xl font-semibold">Overview</h1>
        {meta && meta.quarters.length > 0 && (
          <select
            aria-label="Quarter"
            className="rounded-md border border-border bg-background px-2 py-1 text-sm"
            value={quarter}
            onChange={(e) => router.push({ query: { q: e.target.value } })}
          >
            {meta.quarters.map((q) => (
              <option key={q}>{q}</option>
            ))}
          </select>
        )}
        {status &&
          (status.closedAt ? (
            <Badge tone="ok">
              <Lock className="mr-1 h-3 w-3" />
              closed {status.closedAt}
            </Badge>
          ) : (
            <Badge>open</Badge>
          ))}
      </div>

      {error && <p className="mb-4 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">{error}</p>}
      {meta && meta.quarters.length === 0 && (
        <p className="text-muted-foreground">
          Nothing imported yet.{" "}
          <Link href="/import/" className="text-primary underline">
            Import your bank and card exports
          </Link>{" "}
          to begin.
        </p>
      )}

      {status && meta && (
        <div className="grid gap-4 md:grid-cols-3">
          <Card>
            <CardTitle>Transactions</CardTitle>
            <p className="mt-2 text-3xl font-semibold tabular-nums">{status.total}</p>
            <ul className="mt-3 space-y-1 text-sm">
              {meta.properties.map((p) => (
                <li key={p.code} className="flex justify-between">
                  <Link href={{ pathname: "/review/", query: { q: status.quarter, f: "all", property: p.code } }} className="hover:underline" title="See all rows">
                    {p.code} <span className="text-muted-foreground">{p.name}</span>
                    {p.partial && <span className="text-muted-foreground"> (partial: {p.scopeLabel})</span>}
                  </Link>
                  <span className="tabular-nums">{status.byProperty[p.code] ?? 0}</span>
                </li>
              ))}
            </ul>
          </Card>

          <Card>
            <CardTitle>Needs you</CardTitle>
            <p className="mt-2 flex items-center gap-2 text-3xl font-semibold tabular-nums">
              <Link href={{ pathname: "/review/", query: { q: status.quarter } }} className="hover:underline" title="Open the review queue">
                {status.needsReview}
              </Link>
              {status.needsReview === 0 ? <CheckCircle2 className="h-6 w-6 text-ok" /> : <AlertTriangle className="h-6 w-6 text-warn" />}
            </p>
            <ul className="mt-3 space-y-1 text-sm">
              {Object.entries(status.byReason).map(([r, n]) => (
                <li key={r} className="flex justify-between">
                  <Link href={{ pathname: "/review/", query: { q: status.quarter, reason: r } }} className="text-primary hover:underline">
                    {reasonLabel[r] ?? r}
                  </Link>
                  <span className="tabular-nums">{n}</span>
                </li>
              ))}
              {status.needsReview === 0 && <li className="text-muted-foreground">Nothing to review.</li>}
            </ul>
          </Card>

          <Card>
            <CardTitle>How rows were decided</CardTitle>
            <ul className="mt-3 space-y-1 text-sm">
              <li className="flex justify-between">
                <span>Your decisions</span>
                <span className="tabular-nums">{status.decided}</span>
              </li>
              <li className="flex justify-between">
                <span>Approximate amount matches</span>
                <span className="tabular-nums">{status.approximate}</span>
              </li>
              <li className="flex justify-between">
                <span>Categorized by AI</span>
                <span className="tabular-nums">{status.aiApplied}</span>
              </li>
            </ul>
          </Card>

          <Card className="md:col-span-3">
            <CardTitle>Imported data per account</CardTitle>
            <table className="mt-3 w-full text-sm">
              <tbody>
                {status.accounts.map((a) => (
                  <tr key={a.id} className="border-t border-border">
                    <td className="py-2">{a.label}</td>
                    <td className="py-2 text-muted-foreground">{a.detail}</td>
                    <td className="py-2 text-right">
                      {a.state === "missing" || a.state === "none" ? (
                        <Link href="/import/" title="Import an export covering this quarter">
                          <Badge tone="warn" className="hover:underline">
                            missing → import
                          </Badge>
                        </Link>
                      ) : a.state === "no_activity" ? (
                        <Badge tone="ok">no activity</Badge>
                      ) : a.state === "quiet" ? (
                        <Badge>check</Badge>
                      ) : (
                        <Badge tone="ok">covered</Badge>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </Card>
        </div>
      )}
    </Layout>
  );
}
