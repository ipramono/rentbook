import { BookOpen } from "lucide-react";
import * as React from "react";
import { Button } from "@/components/ui/button";
import { downloadContext } from "@/lib/api";

// Downloads the redacted bookkeeping context to upload into a Claude Project.
export function ContextButton({ size = "sm" }: { size?: "sm" | "md" }) {
  const [state, setState] = React.useState<"idle" | "busy" | "done">("idle");
  const [error, setError] = React.useState<string>();
  const go = async () => {
    setState("busy");
    setError(undefined);
    try {
      await downloadContext();
      setState("done");
    } catch (e) {
      setError(String((e as Error).message));
      setState("idle");
    }
  };
  return (
    <span className="inline-flex flex-col">
      <Button size={size} variant="outline" onClick={go} disabled={state === "busy"} title="Redacted file with your 2026 books and conventions, to upload as knowledge in a Claude Project">
        <BookOpen className="h-4 w-4" /> {state === "busy" ? "Preparing…" : "Context for Claude Project"}
      </Button>
      {state === "done" && <span className="mt-1 text-xs text-muted-foreground">Downloaded. Upload it as knowledge in your Claude Project (replace the old one).</span>}
      {error && <span className="mt-1 max-w-md text-xs text-warn">{error}</span>}
    </span>
  );
}
