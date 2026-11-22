export const reasonLabel: Record<string, string> = {
  no_rule: "No rule matched",
  rule_conflict: "Rules disagree",
  property_ambiguous: "Property unclear",
  ai_low_confidence: "AI unsure",
};

export function categorySourceLabel(src: string): string {
  if (!src) return "no rule";
  if (src === "decision") return "your decision";
  if (src.startsWith("ai-suggested:")) return "AI suggestion (unsure)";
  if (src.startsWith("ai:")) return "AI";
  if (src.startsWith("rule:")) return `rule “${src.slice(5)}”`;
  return src;
}

export function propertySourceLabel(src: string, accountLabel: (id: string) => string): string {
  if (src === "default") return "account default";
  if (src === "decision") return "your decision";
  if (src.startsWith("payment:")) return `paid from ${accountLabel(src.slice(8))}`;
  if (src.startsWith("rule:")) return `rule “${src.slice(5).replace(/^prop:/, "")}”`;
  return src;
}
