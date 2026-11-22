import { Eye, Send, Sparkles } from "lucide-react";
import * as React from "react";
import { Button } from "@/components/ui/button";
import { postJSON, type AskPreview, type AskReply, type Turn } from "@/lib/api";
import { cn } from "@/lib/utils";

type Suggestion = { category: string; property: string; confidence: number };

// "Ask Claude" about one card (SPEC.md §17.4). Nothing is sent without the
// owner's click; the exact redacted text can be previewed first.
export function AskPanel({ cardKey, aiEnabled, onApply }: { cardKey: string; aiEnabled: boolean; onApply: (s: { category?: string; property?: string }) => void }) {
  const [turns, setTurns] = React.useState<Turn[]>([]);
  const [question, setQuestion] = React.useState("Why does this need review, and how would you categorize it?");
  const [preview, setPreview] = React.useState<AskPreview>();
  const [suggestion, setSuggestion] = React.useState<Suggestion>();
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string>();

  const body = () => ({ key: cardKey, question, history: turns });

  const showPreview = async () => {
    setError(undefined);
    try {
      setPreview(await postJSON<AskPreview>("/ai/ask/preview", body()));
    } catch (e) {
      setError(String((e as Error).message));
    }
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
            <span className="text-xs text-muted-foreground"> (confidence {suggestion.confidence.toFixed(2)})</span>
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
        <Button size="sm" variant="outline" onClick={showPreview} disabled={!question.trim()}>
          <Eye className="h-4 w-4" /> Preview what&apos;s sent
        </Button>
        <Button size="sm" onClick={send} disabled={busy || !aiEnabled || !question.trim() || preview?.blocked}>
          <Send className="h-4 w-4" /> {busy ? "Asking…" : "Send"}
        </Button>
        {!aiEnabled && <span className="text-xs text-muted-foreground">AI is off: add `ai: {"{"} enabled: true {"}"}` to private/config.yaml and restart rentbook serve.</span>}
      </div>
      {preview && (
        <div className="mt-2">
          {preview.blocked && (
            <p className="mb-1 text-xs text-warn">
              Would not be sent: {preview.blockedAt === "no deny-list" ? "your deny-list file is missing" : `contains the deny-list entry at ${preview.blockedAt}`}.
            </p>
          )}
          <pre className="max-h-48 overflow-auto rounded-md bg-muted p-2 text-xs whitespace-pre-wrap">{preview.payload}</pre>
          <p className="mt-1 text-xs text-muted-foreground">Sent to {preview.model} only when you press Send.</p>
        </div>
      )}
      {error && <p className="mt-2 text-xs text-warn">{error}</p>}
    </div>
  );
}
