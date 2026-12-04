import { ArrowRight, Check, ClipboardCopy, Flag, RefreshCw } from "lucide-react";
import Link from "next/link";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { api, propertyName, type Meta, type SessionSummary } from "@/lib/api";
import { cn } from "@/lib/utils";

export default function SummaryPage() {
  const [meta, setMeta] = React.useState<Meta>();
  const [s, setS] = React.useState<SessionSummary>();
  const [error, setError] = React.useState<string>();
  const [copied, setCopied] = React.useState(false);

  const load = React.useCallback(() => {
    api<SessionSummary>("/summary").then(setS, (e) => setError(String(e.message)));
  }, []);
  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
    load();
  }, [load]);

  const copy = async () => {
    if (!s) return;
    try {
      await navigator.clipboard.writeText(s.text);
      setCopied(true);
      setTimeout(() => setCopied(false), 4000);
    } catch (e) {
      setError(`Couldn't copy: ${String((e as Error).message)}`);
    }
  };

  return (
    <Layout entity={meta?.entity}>
      <div className="mb-2 flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold">Session summary</h1>
        {s && <span className="text-sm text-muted-foreground">since rentbook started, {s.started}</span>}
        <span className="ml-auto flex gap-2">
          <Button variant="ghost" size="sm" onClick={load} title="Refresh">
            <RefreshCw className="h-4 w-4" />
          </Button>
          <Button onClick={() => void copy()} disabled={!s}>
            {copied ? <Check className="h-4 w-4" /> : <ClipboardCopy className="h-4 w-4" />} {copied ? "Copied" : "Copy as text"}
          </Button>
        </span>
      </div>
      <p className="mb-6 text-xs text-muted-foreground">For your meeting notes or an email to your partners. It contains real data, so paste it only where you&apos;d share the books. Nothing here is saved; restarting rentbook starts a new session.</p>
      {error && <p className="mb-4 text-sm text-warn">{error}</p>}

      {s && (
        <div className="space-y-6">
          <Card>
            <h2 className="font-medium">Decisions ({s.decisions.length})</h2>
            {s.decisions.length === 0 ? (
              <p className="mt-1 text-sm text-muted-foreground">
                Nothing decided yet this session.{" "}
                <Link href="/review/" className="text-primary underline">
                  Go to Review
                </Link>
              </p>
            ) : (
              <table className="mt-2 w-full text-sm">
                <tbody>
                  {s.decisions.map((d, i) => (
                    <tr key={i} className="border-t border-border align-top">
                      <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{d.date}</td>
                      <td className="whitespace-nowrap py-1.5 pr-3 text-muted-foreground">{d.account}</td>
                      <td className="py-1.5 pr-3">
                        <div className="font-mono text-xs">{d.description}</div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1 text-xs">
                          <span className="text-muted-foreground">{d.before}</span>
                          <ArrowRight className="h-3 w-3" />
                          <span className="font-medium">{d.after}</span>
                          {d.note && <span className="text-muted-foreground">· {d.note}</span>}
                          {d.flag && (
                            <Badge tone="ok">
                              <Flag className="mr-1 h-3 w-3" /> discussed
                            </Badge>
                          )}
                        </div>
                      </td>
                      <td className={cn("whitespace-nowrap py-1.5 text-right tabular-nums", d.amount.cents > 0 && "text-ok")}>{d.amount.text}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>

          {(s.rules.length > 0 || s.events.length > 0) && (
            <Card>
              {s.rules.length > 0 && (
                <>
                  <h2 className="font-medium">Rules added ({s.rules.length})</h2>
                  <ul className="mt-1 list-disc pl-5 font-mono text-xs">
                    {s.rules.map((r, i) => (
                      <li key={i}>{r}</li>
                    ))}
                  </ul>
                </>
              )}
              {s.events.length > 0 && (
                <>
                  <h2 className={cn("font-medium", s.rules.length > 0 && "mt-4")}>Also this session</h2>
                  <ul className="mt-1 list-disc pl-5 text-sm">
                    {s.events.map((e, i) => (
                      <li key={i}>{e}</li>
                    ))}
                  </ul>
                </>
              )}
            </Card>
          )}

          <Card>
            <h2 className="font-medium">Still open for discussion ({s.openFlags.length})</h2>
            {s.openFlags.length === 0 ? (
              <p className="mt-1 flex items-center gap-2 text-sm text-muted-foreground">
                <Check className="h-4 w-4 text-ok" /> No open flags.
              </p>
            ) : (
              <table className="mt-2 w-full text-sm">
                <tbody>
                  {s.openFlags.map((f, i) => (
                    <tr key={i} className="border-t border-border align-top">
                      <td className="whitespace-nowrap py-1.5 pr-3 tabular-nums">{f.date}</td>
                      <td className="py-1.5 pr-3">
                        <div className="font-mono text-xs">{f.description}</div>
                        <div className="text-xs">{f.question || "(no question written)"}</div>
                      </td>
                      <td className="whitespace-nowrap py-1.5 pr-3 text-right tabular-nums">{f.amount.text}</td>
                      <td className="py-1.5 text-right">
                        <Link href={{ pathname: "/review/", query: { q: f.quarter, f: "flagged" } }} className="text-xs text-primary underline">
                          open
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>

          <Card>
            <h2 className="font-medium">Totals that changed</h2>
            {s.totals.length === 0 ? (
              <p className="mt-1 text-sm text-muted-foreground">No P&amp;L total changed this session.</p>
            ) : (
              <table className="mt-2 w-full text-sm">
                <thead className="text-left text-xs text-muted-foreground">
                  <tr>
                    <th className="py-1 pr-3 font-medium">Quarter</th>
                    <th className="py-1 pr-3 font-medium">Property</th>
                    <th className="py-1 pr-3 font-medium">Category</th>
                    <th className="py-1 pr-3 text-right font-medium">Before</th>
                    <th className="py-1 pr-3 text-right font-medium">Now</th>
                    <th className="py-1 text-right font-medium">Change</th>
                  </tr>
                </thead>
                <tbody>
                  {s.totals.map((t, i) => (
                    <tr key={i} className="border-t border-border">
                      <td className="py-1.5 pr-3">{t.quarter}</td>
                      <td className="py-1.5 pr-3 font-medium">{propertyName(meta, t.property)}</td>
                      <td className="py-1.5 pr-3">{t.category}</td>
                      <td className="py-1.5 pr-3 text-right tabular-nums text-muted-foreground">{t.before.text}</td>
                      <td className="py-1.5 pr-3 text-right tabular-nums">{t.after.text}</td>
                      <td className={cn("py-1.5 text-right tabular-nums", t.change.cents > 0 ? "text-ok" : "text-foreground")}>{t.change.text}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>
        </div>
      )}
    </Layout>
  );
}
