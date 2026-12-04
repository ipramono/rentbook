import { ClipboardCopy, ClipboardPaste, Eye, Send, Sparkles } from "lucide-react";
import * as React from "react";
import { Button } from "@/components/ui/button";
import { postJSON, type AskPreview, type AskReply, type Turn } from "@/lib/api";
import { cn } from "@/lib/utils";

type Suggestion = { category: string; property: string; confidence: number };

// "Ask Claude" about one card (SPEC.md §17.4). Nothing is sent without the
// owner's click; the exact redacted text can be previewed first.
// parseSuggested reads the "Suggested: <category> · <property>" line that the
// copied instructions ask Claude to end with.
function parseSuggested(text: string, categories: string[], properties: string[]): Suggestion | undefined {
  const m = text.match(/Suggested:\s*([^\n·|]+?)\s*[·|]\s*([^\n]+?)\s*$/im);
  if (!m) return undefined;
  const clean = (s: string) => s.replace(/[*_`"“”]/g, "").trim();
  const cat = categories.find((c) => c.toLowerCase() === clean(m[1]).toLowerCase()) ?? "";
  const prop = properties.find((p) => p.toLowerCase() === clean(m[2]).split(/\s/)[0].toLowerCase()) ?? "";
  return cat || prop ? { category: cat, property: prop, confidence: NaN } : undefined;
}

export function AskPanel({
  cardKey,
  aiEnabled,
  categories,
  properties,
  onApply,
}: {
  cardKey: string;
  aiEnabled: boolean;
  categories: string[];
  properties: string[];
  onApply: (s: { category?: string; property?: string }) => void;
}) {
  const [turns, setTurns] = React.useState<Turn[]>([]);
  const [question, setQuestion] = React.useState("Why does this need review, and how would you categorize it?");
  const [preview, setPreview] = React.useState<AskPreview>();
  const [suggestion, setSuggestion] = React.useState<Suggestion>();
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string>();
  const [copied, setCopied] = React.useState(false);
  const [pasted, setPasted] = React.useState("");

  const body = () => ({ key: cardKey, question, history: turns });

  const showPreview = async () => {
    setError(undefined);
    try {
      setPreview(await postJSON<AskPreview>("/ai/ask/preview", body()));
    } catch (e) {
      setError(String((e as Error).message));
    }
  };
  const copy = async () => {
    setError(undefined);
    try {
      const p = await postJSON<AskPreview>("/ai/ask/preview", body());
      setPreview(p);
      if (!p.copyText) return; // blocked: the preview explains why
      await navigator.clipboard.writeText(p.copyText);
      setCopied(true);
    } catch (e) {
      setError(String((e as Error).message));
    }
  };
  const usePasted = () => {
    const answer = pasted.trim();
    if (!answer) return;
    setTurns((t) => [...t, { role: "owner", text: question }, { role: "claude", text: answer }]);
    setSuggestion(parseSuggested(answer, categories, properties));
    setPasted("");
    setCopied(false);
    setQuestion("");
    setPreview(undefined);
  };
  const send = async () => {
    setBusy(true);
    setError(undefined);
    try {
      const res = await postJSON<AskReply>("/ai/ask", body());
      setTurns((t) => [...t, { role: "owner", text: question }, { role: "claude", text: res.reply }]);
      setSuggestion(res.category || res.property ? { category: res.category, property: res.property, confidence: res.confidence } : undefined);
      setQuestion("");
      setPreview(undefined);
    } catch (e) {
      setError(String((e as Error).message));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mt-5 rounded-md border border-border p-3 text-sm">
      <p className="flex items-center gap-2 font-medium">
        <Sparkles className="h-4 w-4 text-primary" /> Ask Claude about this transaction
      </p>
      <p className="mt-1 text-xs text-muted-foreground">
        Only a redacted version is sent: names, account numbers and exact amounts are masked, and your private deny-list is checked. Please don&apos;t type names.
        For answers that know your whole book, paste into a Claude Project that has the file from &quot;Context for Claude Project&quot; (top right).
      </p>

      {turns.length > 0 && (
        <div className="mt-3 space-y-2">
          {turns.map((t, i) => (
            <p key={i} className={cn("rounded-md px-3 py-2", t.role === "owner" ? "bg-muted" : "border border-border")}>
              <span className="mr-1 text-xs font-medium text-muted-foreground">{t.role === "owner" ? "You" : "Claude"}:</span>
              {t.text}
            </p>
          ))}
        </div>
      )}

      {suggestion && (
        <div className="mt-3 flex flex-wrap items-center gap-2 rounded-md bg-primary/5 px-3 py-2">
          <span>
            Suggests {suggestion.category && <b>{suggestion.category}</b>}
            {suggestion.category && suggestion.property && " · "}
            {suggestion.property && <b>{suggestion.property}</b>}
            {!Number.isNaN(suggestion.confidence) && <span className="text-xs text-muted-foreground"> (confidence {suggestion.confidence.toFixed(2)})</span>}
          </span>
          <Button size="sm" variant="outline" onClick={() => onApply({ category: suggestion.category || undefined, property: suggestion.property || undefined })}>
            Apply to card
          </Button>
          <span className="text-xs text-muted-foreground">then press Accept to save</span>
        </div>
      )}

      <textarea
        aria-label="Question for Claude"
        className="mt-3 w-full rounded-md border border-border bg-background px-2 py-1"
        rows={2}
        value={question}
        onChange={(e) => {
          setQuestion(e.target.value);
          setPreview(undefined);
        }}
      />
      <div className="mt-2 flex flex-wrap items-center gap-2">
        <Button size="sm" onClick={copy} disabled={!question.trim()} title="Copies the redacted text; paste it into the Claude app (included in your subscription)">
          <ClipboardCopy className="h-4 w-4" /> Copy for Claude
        </Button>
        <Button size="sm" variant="outline" onClick={showPreview} disabled={!question.trim()}>
          <Eye className="h-4 w-4" /> Preview
        </Button>
        {aiEnabled && (
          <Button size="sm" variant="outline" onClick={send} disabled={busy || !question.trim() || preview?.blocked} title="Sends via the Claude API (billed per use)">
            <Send className="h-4 w-4" /> {busy ? "Asking…" : "Send via API"}
          </Button>
        )}
      </div>
      {copied && (
        <div className="mt-3 rounded-md bg-muted p-2">
          <p className="text-xs">
            Copied. Paste it into the Claude app or claude.ai. Then, optionally, paste Claude&apos;s answer here to keep it with this card and apply its suggestion.
          </p>
          <textarea
            aria-label="Claude's answer"
            className="mt-2 w-full rounded-md border border-border bg-background px-2 py-1"
            rows={3}
            placeholder="Paste Claude's answer (optional)"
            value={pasted}
            onChange={(e) => setPasted(e.target.value)}
          />
          <Button size="sm" variant="outline" className="mt-1" onClick={usePasted} disabled={!pasted.trim()}>
            <ClipboardPaste className="h-4 w-4" /> Use this answer
          </Button>
        </div>
      )}
      {preview && (
        <div className="mt-2">
          {preview.blocked && (
            <p className="mb-1 text-xs text-warn">
              Would not be sent: {preview.blockedAt === "no deny-list" ? "your deny-list file is missing" : `contains the deny-list entry at ${preview.blockedAt}`}.
            </p>
          )}
          <pre className="max-h-48 overflow-auto rounded-md bg-muted p-2 text-xs whitespace-pre-wrap">{preview.payload}</pre>
          <p className="mt-1 text-xs text-muted-foreground">
            {preview.aiEnabled ? `Copy it for the Claude app, or send it to ${preview.model} via the API.` : "Copy it for the Claude app. Nothing is sent by rentbook itself."}
          </p>
        </div>
      )}
      {error && <p className="mt-2 text-xs text-warn">{error}</p>}
    </div>
  );
}
