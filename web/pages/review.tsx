import { ArrowLeft, ArrowRight, Check, Flag, FlagOff, Sparkles } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { AskPanel } from "@/components/ask-panel";
import { ContextButton } from "@/components/context-button";
import { ReviewTable } from "@/components/review-table";
import { Layout } from "@/components/layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { api, postJSON, type DecisionResult, type Meta, type Proposal, type ReviewCard, type ReviewList } from "@/lib/api";
import { categorySourceLabel, propertySourceLabel, reasonLabel } from "@/lib/labels";
import { cn } from "@/lib/utils";

type Draft = { category: string; property: string; period: string; note: string };
const draftOf = (c: ReviewCard): Draft => ({ category: c.category, property: c.property, period: c.period, note: c.note ?? "" });
const postingMonth = (date: string) => `${date.slice(6, 10)}-${date.slice(0, 2)}`;

export default function ReviewPage() {
  const router = useRouter();
  const q = router.query;
  const [meta, setMeta] = React.useState<Meta>();
  const [list, setList] = React.useState<ReviewList>();
  const [idx, setIdx] = React.useState(0);
  const [draft, setDraft] = React.useState<Draft>();
  const [proposals, setProposals] = React.useState<Proposal[]>([]);
  const [message, setMessage] = React.useState<string>();
  const [error, setError] = React.useState<string>();
  const [busy, setBusy] = React.useState(false);
  const [flagging, setFlagging] = React.useState<string>();
  const [asking, setAsking] = React.useState(false);
  const [finished, setFinished] = React.useState(false);
  const catRef = React.useRef<HTMLSelectElement>(null);
  const monthRef = React.useRef<HTMLInputElement>(null);
  const noteRef = React.useRef<HTMLInputElement>(null);

  const quarter = (q.q as string | undefined) ?? meta?.latest;
  const filter = (q.f as string | undefined) ?? "needs";
  // The Cards/Table choice is remembered in this browser; ?v= in a link wins.
  const savedView = React.useSyncExternalStore(subscribeView, readView, () => "cards" as const);
  // All transactions opens as a table; the other filters use the saved choice.
  const view = q.v === "table" || q.v === "cards" ? q.v : filter === "all" ? "table" : savedView;
  const setView = (v: "cards" | "table", remember = true) => {
    if (remember && filter !== "all") saveView(v);
    void router.push({ query: { ...q, v } });
  };
  const params = new URLSearchParams();
  if (quarter) params.set("quarter", quarter);
  params.set("filter", filter);
  if (q.property) params.set("property", q.property as string);
  if (q.reason) params.set("reason", q.reason as string);
  if (q.keys) params.set("keys", q.keys as string);
  const query = params.toString();

  React.useEffect(() => {
    api<Meta>("/meta").then(setMeta, (e) => setError(String(e.message)));
  }, []);

  const load = React.useCallback(
    (keepKey?: string) =>
      api<ReviewList>(`/review?${query}`).then((l) => {
        setList(l);
        const at = keepKey ? l.cards.findIndex((c) => c.key === keepKey) : -1;
        const i = at >= 0 ? at : 0;
        setIdx(i);
        setDraft(l.cards[i] ? draftOf(l.cards[i]) : undefined);
        setProposals([]);
        setFinished(false);
      }, (e) => setError(String(e.message))),
    [query],
  );
  React.useEffect(() => {
    // ?k=<key> opens that row (links from Reconcile).
    if (router.isReady && quarter) void load(q.k as string | undefined);
  }, [router.isReady, quarter, load, q.k]);

  const card = list?.cards[idx];
  const go = React.useCallback(
    (to: number) => {
      if (!list || to < 0) return;
      if (to >= list.cards.length) {
        setFinished(true);
        setProposals([]);
        return;
      }
      setFinished(false);
      setIdx(to);
      setDraft(draftOf(list.cards[to]));
      setProposals([]);
      setFlagging(undefined);
      setAsking(false);
      setMessage(undefined);
      setError(undefined);
    },
    [list],
  );

  const accept = React.useCallback(async () => {
    if (!card || !draft || busy || list?.closedAt) return;
    if (!draft.category) {
      setError("Pick a category first.");
      catRef.current?.focus();
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const res = await postJSON<DecisionResult>("/decisions", {
        key: card.key,
        category: draft.category,
        property: draft.property,
        period: draft.period === postingMonth(card.date) ? "" : draft.period,
        note: draft.note,
      });
      setList((l) => l && { ...l, cards: l.cards.map((c) => (c.key === card.key ? res.card : c)), needs: Math.max(0, l.needs - (card.reasons.length ? 1 : 0)) });
      if (res.proposals.length) {
        setProposals(res.proposals);
        setMessage("Saved.");
      } else {
        setMessage(undefined);
        go(idx + 1);
      }
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  }, [card, draft, busy, idx, go, list?.closedAt]);

  const resolveProposal = (p: Proposal, added: string | null) => {
    const left = proposals.filter((x) => x !== p);
    setProposals(left);
    if (added) setMessage(`Rule added: ${added}`);
    if (left.length === 0) {
      if (added) {
        const next = list?.cards[idx + 1]?.key;
        void load(next).then(() => !next && setFinished(true));
      } else go(idx + 1);
    }
  };

  // Keyboard shortcuts (ignored while typing).
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (view === "table" || ["INPUT", "SELECT", "TEXTAREA"].includes(el.tagName) || e.metaKey || e.ctrlKey || e.altKey || proposals.length) return;
      const props = meta?.properties ?? [];
      if (e.key === "a") void accept();
      else if (e.key === "s" || e.key === "ArrowRight") go(idx + 1);
      else if (e.key === "ArrowLeft") go(idx - 1);
      else if (e.key === "c") catRef.current?.focus();
      else if (e.key === "m") monthRef.current?.focus();
      else if (e.key === "n") noteRef.current?.focus();
      else if (e.key === "f" && card && !card.flagged) setFlagging("");
      else if (/^[1-9]$/.test(e.key) && props[Number(e.key) - 1] && draft) setDraft({ ...draft, property: props[Number(e.key) - 1].code });
      else return;
      e.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [accept, go, idx, meta, draft, card, proposals.length, view]);

  const setFilter = (f: string) => router.push({ query: { ...(quarter ? { q: quarter } : {}), f, ...(q.property ? { property: q.property } : {}) } });
  const accountLabel = (id: string) => meta?.accounts.find((a) => a.id === id)?.label ?? id;

  const saveFlag = async () => {
    if (!card) return;
    try {
      await postJSON("/flags", { key: card.key, question: flagging ?? "" });
      setList((l) => l && { ...l, flagged: l.flagged + 1, cards: l.cards.map((c) => (c.key === card.key ? { ...c, flagged: true, flag: flagging } : c)) });
      setFlagging(undefined);
    } catch (e) {
      setError(String((e as Error).message));
    }
  };
  const removeFlag = async () => {
    if (!card) return;
    try {
      await api(`/flags/${encodeURIComponent(card.key)}`, { method: "DELETE" });
      setList((l) => l && { ...l, flagged: Math.max(0, l.flagged - 1), cards: l.cards.map((c) => (c.key === card.key ? { ...c, flagged: false, flag: undefined } : c)) });
    } catch (e) {
      setError(String((e as Error).message));
    }
  };

  const decided = card && card.reasons.length === 0 && card.categorySource === "decision";
  const left = list ? list.cards.filter((c) => c.reasons.length > 0).length : 0;

  return (
    <Layout entity={meta?.entity}>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold">Review</h1>
        {meta && (
          <select
            aria-label="Quarter"
            className="rounded-md border border-border bg-background px-2 py-1 text-sm"
            value={quarter}
            onChange={(e) => router.push({ query: { q: e.target.value, f: filter, ...(q.property ? { property: q.property } : {}) } })}
          >
            {meta.quarters.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
        {list && (
          <div className="flex gap-1 text-sm">
            {[
              ["needs", `Needs review (${list.needs})`],
              ["flagged", `Flagged (${list.flagged})`],
              ["all", `All transactions (${list.all})`],
            ].map(([f, label]) => (
              <button key={f} onClick={() => setFilter(f)} className={cn("rounded-md px-3 py-1 hover:bg-muted", filter === f && "bg-muted font-medium")}>
                {label}
              </button>
            ))}
          </div>
        )}
        {meta && (
          <select
            aria-label="Property"
            className="rounded-md border border-border bg-background px-2 py-1 text-sm"
            value={(q.property as string | undefined) ?? ""}
            onChange={(e) => {
              const next: Record<string, string | string[] | undefined> = { ...q, property: e.target.value };
              if (!e.target.value) delete next.property;
              void router.push({ query: next });
            }}
          >
            <option value="">All properties</option>
            {meta.properties.map((p) => (
              <option key={p.code} value={p.code}>
                {p.name}
              </option>
            ))}
          </select>
        )}
        <div className="flex rounded-md border border-border text-sm" role="group" aria-label="View">
          {(["cards", "table"] as const).map((v) => (
            <button key={v} onClick={() => setView(v)} className={cn("px-3 py-1 first:rounded-l-md last:rounded-r-md hover:bg-muted", view === v && "bg-muted font-medium")}>
              {v === "cards" ? "Cards" : "Table"}
            </button>
          ))}
        </div>
        <span className="ml-auto">
          <ContextButton />
        </span>
        {q.keys && (
          <Link href={{ query: { q: quarter, f: "all" } }} className="text-sm text-primary underline">
            showing the {list?.cards.length ?? ""} rows behind a Reconcile entry (any quarter) · show all
          </Link>
        )}
        {(q.property || q.reason) && (
          <Link href={{ query: { q: quarter, f: filter } }} className="text-sm text-primary underline">
            clear filter: {[q.property && (meta?.properties.find((p) => p.code === q.property)?.name ?? q.property), q.reason && reasonLabel[q.reason as string]].filter(Boolean).join(", ")}
          </Link>
        )}
      </div>

      {list && list.cards.length === 0 && (
        <Card>
          <p className="flex items-center gap-2 font-medium">
            <Check className="h-5 w-5 text-ok" /> Nothing {filter === "flagged" ? "flagged" : "to review"} in {list.quarter}.
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {filter !== "all" && list.all > 0 && (
              <>
                <button onClick={() => setFilter("all")} className="text-primary underline">
                  See all {list.all} transactions
                </button>
                {" · "}
              </>
            )}
            <Link href={{ pathname: "/", query: { q: list.quarter } }} className="underline">
              Back to the overview
            </Link>
          </p>
        </Card>
      )}

      {list?.closedAt && (
        <Card className="mb-4 max-w-3xl border-primary/30 bg-primary/5">
          <p className="text-sm">
            <span className="font-medium">{list.quarter} is closed</span> (since {list.closedAt}). Its rows are read-only here. To change one, reopen the quarter on{" "}
            <Link href={{ pathname: "/export/", query: { q: list.quarter } }} className="text-primary underline">
              Export &amp; close
            </Link>
            .
          </p>
        </Card>
      )}

      {view === "table" && list && meta && list.cards.length > 0 && (
        <ReviewTable
          cards={list.cards}
          categories={list.categories}
          properties={meta.properties}
          readOnly={!!list.closedAt}
          onSaved={(before, after) =>
            setList((l) => l && { ...l, cards: l.cards.map((c) => (c.key === after.key ? after : c)), needs: Math.max(0, l.needs - (before.reasons.length && !after.reasons.length ? 1 : 0)) })
          }
          onOpen={(i) => {
            go(i);
            setView("cards", false);
          }}
        />
      )}

      {view === "cards" && finished && list && list.cards.length > 0 && (
        <Card className="max-w-3xl">
          <p className="flex items-center gap-2 text-lg font-medium">
            <Check className="h-5 w-5 text-ok" />
            {left === 0 ? `All done for ${list.quarter}.` : `End of the list. ${left} card${left === 1 ? "" : "s"} still need${left === 1 ? "s" : ""} a decision.`}
          </p>
          <div className="mt-4 flex flex-wrap gap-2">
            {left > 0 && (
              <Button
                onClick={() => {
                  const first = list.cards.findIndex((c) => c.reasons.length > 0);
                  go(first);
                }}
              >
                Go to the first undecided card
              </Button>
            )}
            <Button variant="outline" onClick={() => go(0)}>
              Start over from card 1
            </Button>
            <Link href={{ pathname: "/", query: { q: list.quarter } }} className="self-center px-2 text-sm text-primary underline">
              Back to the overview
            </Link>
          </div>
        </Card>
      )}

      {view === "cards" && !finished && card && draft && meta && list && (
        <>
          <div className="mb-3 max-w-3xl">
            <div className="mb-1 flex justify-between text-sm text-muted-foreground">
              <span>
                Card {idx + 1} of {list.cards.length}
              </span>
              <span>{left === 0 ? "nothing left to decide" : `${left} left to decide`}</span>
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={list.cards.length} aria-valuenow={idx + 1}>
              <div className="h-full bg-primary transition-all" style={{ width: `${((idx + 1) / list.cards.length) * 100}%` }} />
            </div>
          </div>

          <Card className="max-w-3xl">
            <div className="flex items-baseline justify-between gap-4">
              <p className="text-sm text-muted-foreground">
                {card.account}{card.cardMember ? ` (card: ${card.cardMember})` : ""} · {card.date}
              </p>
              <p className={cn("text-2xl font-semibold tabular-nums", card.amount.cents > 0 && "text-ok")}>{card.amount.text}</p>
            </div>
            <p className="mt-2 break-words font-mono text-sm">{card.description}</p>

            <div className="mt-3 flex flex-wrap gap-2">
              {card.reasons.map((r) => (
                <Badge key={r} tone="warn">
                  {reasonLabel[r] ?? r}
                </Badge>
              ))}
              {decided && <Badge tone="ok">decided</Badge>}
              {card.categorySource.startsWith("ai") && (
                <Badge>
                  <Sparkles className="mr-1 h-3 w-3" />
                  AI
                </Badge>
              )}
            </div>
            {card.detail && <p className="mt-2 text-xs text-muted-foreground">{card.detail}</p>}

            {card.flagged && (
              <div className="mt-4 flex items-start justify-between gap-3 rounded-md border border-primary/30 bg-primary/5 p-3 text-sm">
                <span className="flex items-start gap-2">
                  <Flag className="mt-0.5 h-4 w-4 text-primary" />
                  <span>
                    <span className="font-medium">To discuss:</span> {card.flag || "(no question)"}
                  </span>
                </span>
                <Button variant="ghost" size="sm" onClick={removeFlag}>
                  <FlagOff className="h-4 w-4" /> Remove flag
                </Button>
              </div>
            )}

            <div className="mt-5 grid gap-4 sm:grid-cols-[8rem_1fr] sm:items-center">
              <label className="text-sm font-medium" htmlFor="category">
                Category <kbd className="text-xs text-muted-foreground">c</kbd>
              </label>
              <div className="flex flex-wrap items-center gap-2">
                <select
                  id="category"
                  ref={catRef}
                  className="rounded-md border border-border bg-background px-2 py-1.5 text-sm"
                  value={draft.category}
                  onChange={(e) => setDraft({ ...draft, category: e.target.value })}
                >
                  <option value="">Choose…</option>
                  {list.categories.map((c) => (
                    <option key={c}>{c}</option>
                  ))}
                </select>
                <span className="text-xs text-muted-foreground">{draft.category === card.category ? categorySourceLabel(card.categorySource) : "your choice"}</span>
              </div>

              <span className="text-sm font-medium">
                Property <kbd className="text-xs text-muted-foreground">1–{meta.properties.length}</kbd>
              </span>
              <div className="flex flex-wrap items-center gap-2">
                {meta.properties.map((p, i) => (
                  <Button
                    key={p.code}
                    size="sm"
                    variant={draft.property === p.code ? "primary" : "outline"}
                    onClick={() => setDraft({ ...draft, property: p.code })}
                    title={`${p.name} (${i + 1})`}
                  >
                    {p.name}
                  </Button>
                ))}
                <span className="text-xs text-muted-foreground">
                  {draft.property === card.property ? propertySourceLabel(card.propertySource, accountLabel) : "your choice"}
                </span>
              </div>

              <label className="text-sm font-medium" htmlFor="month">
                Month <kbd className="text-xs text-muted-foreground">m</kbd>
              </label>
              <div className="flex items-center gap-2">
                <input
                  id="month"
                  ref={monthRef}
                  type="month"
                  className="rounded-md border border-border bg-background px-2 py-1 text-sm"
                  value={draft.period}
                  onChange={(e) => setDraft({ ...draft, period: e.target.value || postingMonth(card.date) })}
                />
                {draft.period !== postingMonth(card.date) && <span className="text-xs text-muted-foreground">booked in a different month than posted</span>}
              </div>

              <label className="text-sm font-medium" htmlFor="note">
                Note <kbd className="text-xs text-muted-foreground">n</kbd>
              </label>
              <input
                id="note"
                ref={noteRef}
                className="rounded-md border border-border bg-background px-2 py-1 text-sm"
                value={draft.note}
                placeholder="Optional, appears in the sheet's Notes column"
                onChange={(e) => setDraft({ ...draft, note: e.target.value })}
              />
            </div>

            {flagging !== undefined && (
              <div className="mt-4 flex gap-2">
                <input
                  autoFocus
                  className="flex-1 rounded-md border border-border bg-background px-2 py-1 text-sm"
                  placeholder="Question for your partners, e.g. Was this repair for WW or FK?"
                  value={flagging}
                  onChange={(e) => setFlagging(e.target.value)}
                  onKeyDown={(e) => e.key === "Enter" && void saveFlag()}
                />
                <Button size="sm" onClick={saveFlag}>
                  Save flag
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setFlagging(undefined)}>
                  Cancel
                </Button>
              </div>
            )}

            {error && <p className="mt-4 rounded-md border border-warn/40 bg-warn/10 p-2 text-sm">{error}</p>}
            {message && <p className="mt-4 text-sm text-ok">{message}</p>}

            {proposals.length > 0 ? (
              <div className="mt-5 space-y-3">
                {proposals.map((p) => (
                  <ProposalBox key={p.kind} p={p} cardKey={card.key} onDone={resolveProposal} />
                ))}
              </div>
            ) : (
              <div className="mt-6 flex flex-wrap items-center gap-2 border-t border-border pt-4">
                <Button variant="ghost" onClick={() => go(idx - 1)} disabled={idx === 0} title="Previous card (←)">
                  <ArrowLeft className="h-4 w-4" /> Back
                </Button>
                {decided ? (
                  <>
                    <Button variant="outline" onClick={accept} disabled={busy || !!list.closedAt} title="Save your changes to this card (a)">
                      <Check className="h-4 w-4" /> Save changes
                    </Button>
                    <Button onClick={() => go(idx + 1)} title="Next card (→)">
                      Next <ArrowRight className="h-4 w-4" />
                    </Button>
                  </>
                ) : (
                  <>
                    <Button onClick={accept} disabled={busy || !!list.closedAt} title="Save and go to the next card (a)">
                      <Check className="h-4 w-4" /> Accept &amp; next <kbd className="text-xs opacity-70">a</kbd>
                    </Button>
                    <Button variant="outline" onClick={() => go(idx + 1)} title="Leave this card for later (s or →)">
                      Skip <ArrowRight className="h-4 w-4" />
                    </Button>
                  </>
                )}
                <span className="mx-1 h-5 w-px bg-border" aria-hidden />
                {!card.flagged && flagging === undefined && (
                  <Button variant="ghost" onClick={() => setFlagging("")}>
                    <Flag className="h-4 w-4" /> Discuss on call <kbd className="text-xs text-muted-foreground">f</kbd>
                  </Button>
                )}
                {!asking && (
                  <Button variant="ghost" onClick={() => setAsking(true)}>
                    <Sparkles className="h-4 w-4" /> Ask Claude
                  </Button>
                )}
              </div>
            )}
            {asking && proposals.length === 0 && (
              <AskPanel
                key={card.key}
                cardKey={card.key}
                aiEnabled={meta.aiEnabled}
                categories={list.categories}
                properties={meta.properties.map((p) => p.code)}
                onApply={(sg) => setDraft({ ...draft, category: sg.category ?? draft.category, property: sg.property ?? draft.property })}
              />
            )}
          </Card>
        </>
      )}
      {error && !card && <p className="mt-4 rounded-md border border-warn/40 bg-warn/10 p-3 text-sm">{error}</p>}
    </Layout>
  );
}

function ProposalBox({ p, cardKey, onDone }: { p: Proposal; cardKey: string; onDone: (p: Proposal, added: string | null) => void }) {
  const [match, setMatch] = React.useState(p.match);
  const [shown, setShown] = React.useState(p);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const body = { key: cardKey, kind: p.kind, match, category: p.category ?? "", property: p.property ?? "" };

  const preview = async () => {
    setBusy(true);
    setError(undefined);
    try {
      setShown(await postJSON<Proposal>("/rules/preview", body));
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };
  const add = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const res = await postJSON<{ rule: string }>("/rules", body);
      onDone(p, res.rule);
    } catch (e) {
      setError(String((e as Error).message));
      setBusy(false);
    }
  };

  return (
    <div className="rounded-md border border-border bg-muted/50 p-3 text-sm">
      <p className="font-medium">Save this as a {p.kind} rule, so similar rows are handled automatically?</p>
      <div className="mt-2 flex gap-2">
        <input
          aria-label="Pattern"
          className="flex-1 rounded-md border border-border bg-background px-2 py-1 font-mono text-xs"
          value={match}
          onChange={(e) => setMatch(e.target.value)}
        />
        {match !== shown.match && (
          <Button size="sm" variant="outline" onClick={preview} disabled={busy}>
            Check pattern
          </Button>
        )}
      </div>
      <p className="mt-2 font-mono text-xs text-muted-foreground">{shown.rule}</p>
      <p className="mt-1 text-xs">
        Would also decide {shown.matched} other stored transaction{shown.matched === 1 ? "" : "s"}; {shown.changed} would change.
      </p>
      {shown.warning && <p className="mt-1 text-xs text-warn">{shown.warning}</p>}
      {error && <p className="mt-1 text-xs text-warn">{error}</p>}
      <div className="mt-3 flex gap-2">
        <Button size="sm" onClick={add} disabled={busy || match !== shown.match}>
          Add rule
        </Button>
        <Button size="sm" variant="outline" onClick={() => onDone(p, null)} disabled={busy}>
          This row only
        </Button>
      </div>
    </div>
  );
}

const viewKey = "rentbook.review.view";
const viewListeners = new Set<() => void>();
function readView(): "cards" | "table" {
  try {
    return localStorage.getItem(viewKey) === "table" ? "table" : "cards";
  } catch {
    return "cards";
  }
}
function saveView(v: "cards" | "table") {
  try {
    localStorage.setItem(viewKey, v);
  } catch {
    // private window or blocked storage: the choice just isn't remembered
  }
  viewListeners.forEach((f) => f());
}
function subscribeView(f: () => void) {
  viewListeners.add(f);
  return () => {
    viewListeners.delete(f);
  };
}
