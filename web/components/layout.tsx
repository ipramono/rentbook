import { CalendarRange, History, LayoutDashboard, ListChecks, Lock, Scale, Table2, Upload, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { cn } from "@/lib/utils";

// Overview is home; then looking things up (most visits); then the quarter's
// steps in the order they're done; then the session log.
const nav: { href: string; label: string; icon: LucideIcon; ready: boolean; gap?: boolean }[] = [
  { href: "/", label: "Overview", icon: LayoutDashboard, ready: true },
  { href: "/review/?f=all", label: "Transactions", icon: Table2, ready: true },
  { href: "/year/", label: "Year", icon: CalendarRange, ready: true },
  { href: "/import/", label: "Import", icon: Upload, ready: true, gap: true },
  { href: "/review/", label: "Review", icon: ListChecks, ready: true },
  { href: "/reconcile/", label: "Reconcile", icon: Scale, ready: true },
  { href: "/export/", label: "Export & close", icon: Lock, ready: true },
  { href: "/summary/", label: "Session", icon: History, ready: true, gap: true },
];

export function Layout({ entity, children }: { entity?: string; children: React.ReactNode }) {
  const { pathname, query } = useRouter();
  // Keep the quarter being looked at when jumping between screens that take one.
  const quarter = typeof query.q === "string" ? query.q : undefined;
  const target = (href: string) => {
    if (!quarter || !href.startsWith("/review/")) return href;
    return href + (href.includes("?") ? "&" : "?") + "q=" + encodeURIComponent(quarter);
  };
  const isReview = pathname === "/review" || pathname === "/review/";
  const active = (href: string) => {
    if (href.startsWith("/review/")) return isReview && (query.f === "all") === href.includes("f=all");
    return pathname === href || pathname + "/" === href;
  };
  return (
    <div className="min-h-screen">
      <header className="border-b border-border">
        <div className="mx-auto flex max-w-6xl items-center gap-5 px-6 py-3">
          <span className="shrink-0 whitespace-nowrap font-semibold" title="Runs on this computer only">rentbook{entity ? <span className="font-normal text-muted-foreground"> · {entity}</span> : null}</span>
          <nav className="flex flex-wrap gap-0.5 text-sm">
            {nav.map((n) => (
              <React.Fragment key={n.href}>
                {n.gap && <span aria-hidden className="mx-1 h-5 w-px self-center bg-border" />}
                {n.ready ? (
                  <Link
                    href={target(n.href)}
                    className={cn("flex items-center gap-1.5 whitespace-nowrap rounded-md px-2 py-1.5 hover:bg-muted", active(n.href) && "bg-muted font-medium")}
                  >
                    <n.icon className="h-4 w-4 text-muted-foreground" aria-hidden />
                    {n.label}
                  </Link>
                ) : (
                  <span className="flex cursor-not-allowed items-center gap-1.5 rounded-md px-2.5 py-1.5 text-muted-foreground/60" title="Coming next">
                    <n.icon className="h-4 w-4" aria-hidden />
                    {n.label}
                  </span>
                )}
              </React.Fragment>
            ))}
          </nav>
        </div>
      </header>
      <main className="mx-auto max-w-6xl px-6 py-8">{children}</main>
    </div>
  );
}
