import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { api, type Meta, type Year, type YearQuarter } from "@/lib/api";
import { cn } from "@/lib/utils";

function QuarterHead({ q }: { q: YearQuarter }) {
  const label = q.quarter.slice(4);
  const badge = {
    empty: <Badge>no data</Badge>,
    complete: <Badge tone="ok">complete</Badge>,
    closed: <Badge tone="ok">closed {q.closedAt}</Badge>,
    in_progress: <Badge>in progress</Badge>,
    incomplete: <Badge tone="warn">incomplete</Badge>,
  }[q.state];
  const why: string[] = [];
  if (q.needsReview > 0) why.push(`${q.needsReview} row${q.needsReview === 1 ? "" : "s"} need review`);
  if (q.missingAccounts?.length) why.push(`no data imported for: ${q.missingAccounts.join(", ")}`);
  if (q.quietAccounts?.length) why.push(`check (quiet, or export ends early): ${q.quietAccounts.join(", ")}`);
  return (
    <th className="px-3 py-2 text-right align-bottom font-medium">
      {q.state === "empty" ? (
        <span>{label}</span>
      ) : (
        <Link href={{ pathname: "/", query: { q: q.quarter } }} className="hover:underline" title="Open this quarter's overview">
          {label}
        </Link>
      )}
      <div className="mt-1" title={why.join("; ")}>
        {badge}
      </div>
    </th>
  );
}

export default function YearPage() {
  const router = useRouter();
  const [meta, setMeta] = React.useState<Meta>();
  const [loaded, setLoaded] = React.useState<Year>();
  const [error, setError] = React.useState<string>();
  const wanted = router.query.year as string | undefined;
  const data = !wanted || loaded?.year === Number(wanted) ? loaded : undefined;

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);
  React.useEffect(() => {
    if (!router.isReady) return;
    api<Year>(`/year${wanted ? `?year=${encodeURIComponent(wanted)}` : ""}`).then(setLoaded, (e) => setError(String(e.message)));
  }, [router.isReady, wanted]);

  const incomplete = data?.quarters.filter((q) => q.state === "incomplete") ?? [];

  return (
    <Layout entity={meta?.entity}>
      <div className="mb-2 flex items-center gap-4">
        <h1 className="text-2xl font-semibold">Year</h1>
        {data && data.years.length > 0 && (
          <select
            aria-label="Year"
            className="rounded-md border border-border bg-background px-2 py-1 text-sm"
            value={data.year}
            onChange={(e) => router.push({ query: { year: e.target.value } })}
          >
            {data.years.map((y) => (
              <option key={y}>{y}</option>
            ))}
          </select>
        )}
      </div>
      <p className="mb-6 text-sm text-muted-foreground">
        Totals per property and category from your categorized transactions. Payments, transfers and Due To/From lines are left out, as in the sheet.
      </p>
      {error && <p className="mb-4 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">{error}</p>}

      {incomplete.length > 0 && (
        <div className="mb-6 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">
          <p className="font-medium">Some quarters aren&apos;t final yet:</p>
          <ul className="mt-1 list-disc pl-5">
            {incomplete.map((q) => (
              <li key={q.quarter}>
                {q.quarter}: {[q.missingAccounts?.length && `no data imported for ${q.missingAccounts.join(", ")}`, q.needsReview > 0 && `${q.needsReview} row(s) need review`].filter(Boolean).join("; ")}.{" "}
                <Link href="/import/" className="underline">
                  Import exports
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}

      {data && (
        <div className="space-y-6">
          {data.properties.map((p) => (
            <Card key={p.code} className="overflow-x-auto p-0">
              <table className="w-full text-sm">
                <thead className="border-b border-border">
                  <tr>
                    <th className="px-4 py-2 text-left font-semibold">
                      {p.code} <span className="font-normal text-muted-foreground">{p.name}</span>
                      {p.partial && <span className="font-normal text-muted-foreground"> · partial ({p.scopeLabel})</span>}
                    </th>
                    {data.quarters.map((q) => (
                      <QuarterHead key={q.quarter} q={q} />
                    ))}
                    <th className="px-4 py-2 text-right align-bottom font-medium">Total</th>
                  </tr>
                </thead>
                <tbody>
                  {p.rows.length === 0 && (
                    <tr>
                      <td colSpan={6} className="px-4 py-3 text-muted-foreground">
                        No activity this year.
                      </td>
                    </tr>
                  )}
                  {[...p.rows, p.net].map((r) => {
                    const net = r === p.net;
                    return (
                      <tr key={r.category} className={cn("border-t border-border", net && "bg-muted font-semibold")}>
                        <td className="px-4 py-1.5">{r.category}</td>
                        {r.quarters.map((m, i) => (
                          <td key={i} className={cn("px-3 py-1.5 text-right tabular-nums", m.cents === 0 && "text-muted-foreground/60")}>
                            {m.text}
                          </td>
                        ))}
                        <td className="px-4 py-1.5 text-right tabular-nums">{r.total.text}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </Card>
          ))}
        </div>
      )}
    </Layout>
  );
}
