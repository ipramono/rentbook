import { AlertTriangle, CheckCircle2, FileUp, XCircle } from "lucide-react";
import Link from "next/link";
import * as React from "react";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardTitle } from "@/components/ui/card";
import { api, importFiles, type ImportFileResult, type ImportResult, type Meta } from "@/lib/api";
import { cn } from "@/lib/utils";

export default function ImportPage() {
  const [meta, setMeta] = React.useState<Meta>();
  const [picked, setPicked] = React.useState<File[]>([]);
  const [results, setResults] = React.useState<ImportFileResult[]>([]);
  const [last, setLast] = React.useState<ImportResult>();
  const [busy, setBusy] = React.useState(false);
  const [dragging, setDragging] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const input = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);

  const add = (list: FileList | null) => {
    if (!list) return;
    const incoming = Array.from(list);
    setPicked((cur) => [...cur.filter((c) => !incoming.some((i) => i.name === c.name)), ...incoming]);
  };

  const run = async (files: File[], account?: string) => {
    setBusy(true);
    setError(undefined);
    try {
      const res = await importFiles(files, account);
      setLast(res);
      setResults((cur) => [...cur.filter((c) => !res.files.some((r) => r.name === c.name)), ...res.files]);
      setPicked((cur) => cur.filter((c) => res.files.some((r) => r.name === c.name && r.needsAccount)));
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };

  const fileFor = (name: string) => picked.find((p) => p.name.replace(/[^A-Za-z0-9._-]+/g, "_") === name || p.name === name);

  return (
    <Layout entity={meta?.entity}>
      <h1 className="mb-2 text-2xl font-semibold">Import</h1>
      <p className="mb-6 text-sm text-muted-foreground">
        Drop the CSV exports you downloaded from the bank and card sites. Overlapping exports are fine: rows already imported are recognized and skipped.
      </p>

      <div
        role="button"
        tabIndex={0}
        onClick={() => input.current?.click()}
        onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && input.current?.click()}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          add(e.dataTransfer.files);
        }}
        className={cn(
          "flex cursor-pointer flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed border-border p-10 text-center hover:bg-muted",
          dragging && "border-primary bg-muted",
        )}
      >
        <FileUp className="h-8 w-8 text-muted-foreground" />
        <p className="font-medium">Drop CSV files here, or click to choose</p>
        <p className="text-xs text-muted-foreground">Up to 30 files at once. Files stay on this computer.</p>
        <input ref={input} type="file" accept=".csv,text/csv" multiple hidden onChange={(e) => add(e.target.files)} />
      </div>

      {picked.length > 0 && (
        <Card className="mt-4">
          <div className="flex items-center justify-between">
            <CardTitle>Ready to import</CardTitle>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setPicked([])} disabled={busy}>
                Clear
              </Button>
              <Button size="sm" onClick={() => run(picked.filter((p) => !results.some((r) => r.name === p.name && r.needsAccount)))} disabled={busy}>
                {busy ? "Importing…" : `Import ${picked.length} file${picked.length === 1 ? "" : "s"}`}
              </Button>
            </div>
          </div>
          <ul className="mt-3 space-y-1 text-sm">
            {picked.map((f) => (
              <li key={f.name} className="flex justify-between">
                <span>{f.name}</span>
                <span className="tabular-nums text-muted-foreground">{(f.size / 1024).toFixed(1)} KB</span>
              </li>
            ))}
          </ul>
        </Card>
      )}

      {error && <p className="mt-4 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">{error}</p>}

      {results.length > 0 && (
        <Card className="mt-4">
          <CardTitle>Results</CardTitle>
          <table className="mt-3 w-full text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr>
                <th className="py-1 font-normal">File</th>
                <th className="py-1 font-normal">Account</th>
                <th className="py-1 text-right font-normal">Read</th>
                <th className="py-1 text-right font-normal">New</th>
                <th className="py-1 text-right font-normal">Already had</th>
                <th className="py-1"></th>
              </tr>
            </thead>
            <tbody>
              {results.map((r) => (
                <tr key={r.name} className="border-t border-border align-top">
                  <td className="py-2">{r.name}</td>
                  <td className="py-2">
                    {r.needsAccount && meta ? (
                      <AccountPicker meta={meta} disabled={busy || !fileFor(r.name)} onPick={(id) => run([fileFor(r.name)!], id)} />
                    ) : (
                      (r.accountLabel ?? "—")
                    )}
                  </td>
                  <td className="py-2 text-right tabular-nums">{r.read}</td>
                  <td className="py-2 text-right tabular-nums">{r.new}</td>
                  <td className="py-2 text-right tabular-nums">{r.present}</td>
                  <td className="py-2 pl-3">
                    {r.needsAccount ? (
                      <Badge tone="warn">which account is this?</Badge>
                    ) : r.error ? (
                      <span className="flex items-start gap-1 text-warn">
                        <XCircle className="mt-0.5 h-4 w-4 shrink-0" />
                        <span className="whitespace-pre-wrap">{r.error}</span>
                      </span>
                    ) : r.warnings?.length ? (
                      <span className="flex items-start gap-1 text-warn">
                        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                        <span>{r.warnings.join("; ")}</span>
                      </span>
                    ) : (
                      <span className="flex items-center gap-1 text-muted-foreground">
                        <CheckCircle2 className="h-4 w-4 text-ok" />
                        {r.skipped > 0 && `${r.skipped} before the books start (skipped)`}
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {last?.summary && (
            <p className="mt-4 text-sm text-muted-foreground">
              {last.summary}.
              {last.denyUpdated && ` Deny-list: ${last.denyTotal} automatic entries (${last.denyNew} new).`}{" "}
              <Link href="/" className="text-primary underline">
                Back to the overview
              </Link>
            </p>
          )}
        </Card>
      )}
    </Layout>
  );
}

function AccountPicker({ meta, disabled, onPick }: { meta: Meta; disabled: boolean; onPick: (id: string) => void }) {
  const [id, setId] = React.useState("");
  return (
    <span className="flex gap-2">
      <select aria-label="Account" className="rounded-md border border-border bg-background px-2 py-1" value={id} onChange={(e) => setId(e.target.value)}>
        <option value="">Choose account…</option>
        {meta.accounts.map((a) => (
          <option key={a.id} value={a.id}>
            {a.label}
          </option>
        ))}
      </select>
      <Button size="sm" variant="outline" disabled={disabled || !id} onClick={() => onPick(id)}>
        Import as this
      </Button>
    </span>
  );
}
