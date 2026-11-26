import { AlertTriangle, Check, ClipboardCopy, Lock, LockOpen } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { api, postJSON, type ExportData, type ExportProperty, type Meta } from "@/lib/api";
import { cn } from "@/lib/utils";

function PropertyExport({ p, quarter, disabled }: { p: ExportProperty; quarter: string; disabled: boolean }) {
  const [copied, setCopied] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const tab = `${p.code}Q${quarter.slice(5)}`;
  const copy = async () => {
    setError(undefined);
    try {
      await navigator.clipboard.writeText(p.tsv);
      setCopied(true);
      setTimeout(() => setCopied(false), 4000);
    } catch (e) {
      setError(`Couldn't copy: ${String((e as Error).message)}`);
    }
  };
  const shown = p.totals.filter((t) => t.amount.cents !== 0);
  return (
    <Card className="flex flex-col">
      <div className="flex items-baseline justify-between gap-2">
        <h2 className="text-lg font-semibold">
          {p.name} <span className="text-sm font-normal text-muted-foreground">({p.code})</span>
        </h2>
        {p.partial && <Badge title={p.scopeLabel}>partial</Badge>}
      </div>
      <p className="mt-1 text-sm text-muted-foreground">
        {p.rows} row{p.rows === 1 ? "" : "s"} · P&amp;L net <span className={cn("font-medium tabular-nums", p.net.cents >= 0 ? "text-ok" : "text-foreground")}>{p.net.text}</span>
      </p>
      <Button className="mt-4" onClick={copy} disabled={disabled || p.rows === 0}>
        {copied ? <Check className="h-4 w-4" /> : <ClipboardCopy className="h-4 w-4" />} {copied ? `Copied ${p.rows} rows` : `Copy ${p.name} rows`}
      </Button>
      <p className="mt-2 text-xs text-muted-foreground">
        Then open the <span className="font-medium text-foreground">{tab}</span> tab, click cell <span className="font-medium text-foreground">B5</span> and paste (⌘V).
      </p>
      {error && <p className="mt-2 text-xs text-warn">{error}</p>}
      <details className="mt-4 text-sm">
        <summary className="cursor-pointer text-muted-foreground hover:text-foreground">Totals to check against the sheet</summary>
        <table className="mt-2 w-full">
          <tbody>
            {shown.length === 0 && (
              <tr>
                <td className="text-muted-foreground">no P&amp;L activity</td>
              </tr>
            )}
            {shown.map((t) => (
              <tr key={t.category} className="border-t border-border">
                <td className="py-1">{t.category}</td>
                <td className="py-1 text-right tabular-nums">{t.amount.text}</td>
              </tr>
            ))}
            <tr className="border-t border-border font-medium">
              <td className="py-1">Net</td>
              <td className="py-1 text-right tabular-nums">{p.net.text}</td>
            </tr>
          </tbody>
        </table>
      </details>
    </Card>
  );
}

export default function ExportPage() {
  const router = useRouter();
  const [meta, setMeta] = React.useState<Meta>();
  const [data, setData] = React.useState<ExportData>();
  const [error, setError] = React.useState<string>();
  const [confirming, setConfirming] = React.useState<"close" | "reopen">();
  const [busy, setBusy] = React.useState(false);
  const quarter = (router.query.q as string | undefined) ?? meta?.latest;

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);
  const load = React.useCallback(() => {
    if (!quarter) return;
    api<ExportData>(`/export?quarter=${encodeURIComponent(quarter)}`).then(setData, (e) => setError(String(e.message)));
  }, [quarter]);
  React.useEffect(() => {
    if (router.isReady) load();
  }, [router.isReady, load]);

  const act = async (what: "close" | "reopen") => {
    if (!data) return;
    setBusy(true);
    setError(undefined);
    try {
      await postJSON(`/quarters/${data.quarter}/${what}`, {});
      setConfirming(undefined);
      load();
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };

  const shown = data && data.quarter === quarter ? data : undefined;
  return (
    <Layout entity={meta?.entity}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold">Export &amp; close</h1>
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
        {shown?.closedAt ? (
          <Badge tone="ok">
            <Lock className="mr-1 h-3 w-3" /> closed {shown.closedAt}
          </Badge>
        ) : shown ? (
          <Badge>open{shown.reopenedAt ? ` · reopened ${shown.reopenedAt}` : ""}</Badge>
        ) : null}
      </div>
      {error && <p className="mb-4 text-sm text-warn">{error}</p>}

      {shown && shown.needsReview > 0 && (
        <Card className="mb-6 border-warn/40 bg-warn/5">
          <p className="flex items-center gap-2 font-medium">
            <AlertTriangle className="h-5 w-5 text-warn" /> {shown.needsReview} row{shown.needsReview === 1 ? "" : "s"} in {shown.quarter} still need{shown.needsReview === 1 ? "s" : ""} review
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            Copying is off until every row is decided, so the sheet never gets a blank category.{" "}
            <Link href={{ pathname: "/review/", query: { q: shown.quarter } }} className="text-primary underline">
              Go to Review
            </Link>
          </p>
        </Card>
      )}
      {shown && shown.issues > 0 && (
        <p className="mb-6 text-sm text-muted-foreground">
          {shown.issues} reconciliation item{shown.issues === 1 ? "" : "s"} to look at (unmatched payments, unpaid card shares, transfers).{" "}
          <Link href={{ pathname: "/reconcile/", query: { q: shown.quarter } }} className="text-primary underline">
            See Reconcile
          </Link>
        </p>
      )}

      {shown && (
        <div className="grid gap-4 md:grid-cols-3">
          {shown.properties.map((p) => (
            <PropertyExport key={p.code} p={p} quarter={shown.quarter} disabled={shown.needsReview > 0} />
          ))}
        </div>
      )}

      {shown && shown.lateItems.length > 0 && (
        <Card className="mt-6">
          <h2 className="font-medium">Late items: patch these into closed quarters</h2>
          <p className="mt-1 text-sm text-muted-foreground">Posted in {shown.quarter}, but they belong to a quarter that was already closed.</p>
          <table className="mt-3 w-full text-sm">
            <tbody>
              {shown.lateItems.map((l, i) => (
                <tr key={i} className="border-t border-border">
                  <td className="py-1 pr-3">
                    {l.property}Q{l.belongsTo.slice(5)}
                  </td>
                  <td className="py-1 pr-3 tabular-nums">{l.date}</td>
                  <td className="py-1 pr-3 font-mono text-xs">{l.description}</td>
                  <td className="py-1 pr-3">{l.category}</td>
                  <td className="py-1 text-right tabular-nums">{l.amount.text}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}

      {shown && (
        <Card className="mt-6 max-w-3xl">
          {shown.closedAt ? (
            <>
              <h2 className="flex items-center gap-2 font-medium">
                <Lock className="h-4 w-4" /> {shown.quarter} is closed
              </h2>
              <p className="mt-1 text-sm text-muted-foreground">
                Its rows are read-only in Review, and new rules don&apos;t change them. Reopen it only to correct something that&apos;s already in the sheet; the reopen is recorded.
              </p>
              {confirming === "reopen" ? (
                <div className="mt-3 flex gap-2">
                  <Button variant="outline" onClick={() => void act("reopen")} disabled={busy}>
                    <LockOpen className="h-4 w-4" /> Yes, reopen {shown.quarter}
                  </Button>
                  <Button variant="ghost" onClick={() => setConfirming(undefined)}>
                    Cancel
                  </Button>
                </div>
              ) : (
                <Button className="mt-3" variant="outline" onClick={() => setConfirming("reopen")}>
                  <LockOpen className="h-4 w-4" /> Reopen quarter
                </Button>
              )}
            </>
          ) : (
            <>
              <h2 className="font-medium">Close {shown.quarter}</h2>
              <p className="mt-1 text-sm text-muted-foreground">
                After pasting all tabs: closing locks this quarter&apos;s rows so the sheet and rentbook stay the same. Anything that later turns out to belong here shows up as a late item in the next quarter.
              </p>
              {confirming === "close" ? (
                <div className="mt-3 flex gap-2">
                  <Button onClick={() => void act("close")} disabled={busy}>
                    <Lock className="h-4 w-4" /> Yes, close {shown.quarter}
                  </Button>
                  <Button variant="ghost" onClick={() => setConfirming(undefined)}>
                    Cancel
                  </Button>
                </div>
              ) : (
                <Button className="mt-3" onClick={() => setConfirming("close")} disabled={shown.needsReview > 0} title={shown.needsReview > 0 ? "Decide every row first" : undefined}>
                  <Lock className="h-4 w-4" /> Close quarter
                </Button>
              )}
            </>
          )}
        </Card>
      )}
    </Layout>
  );
}
