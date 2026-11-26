import Link from "next/link";
import { useRouter } from "next/router";
import * as React from "react";
import { cn } from "@/lib/utils";

const nav = [
  { href: "/", label: "Overview", ready: true },
  { href: "/year/", label: "Year", ready: true },
  { href: "/import/", label: "Import", ready: true },
  { href: "/review/", label: "Review", ready: true },
  { href: "/review/?f=all", label: "Transactions", ready: true },
  { href: "/reconcile/", label: "Reconcile", ready: true },
  { href: "/export/", label: "Export & close", ready: true },
  { href: "/summary/", label: "Session", ready: true },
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
        <div className="mx-auto flex max-w-6xl items-center gap-8 px-6 py-3">
          <span className="font-semibold">rentbook{entity ? <span className="font-normal text-muted-foreground"> · {entity}</span> : null}</span>
          <nav className="flex gap-1 text-sm">
            {nav.map((n) =>
              n.ready ? (
                <Link
                  key={n.href}
                  href={target(n.href)}
                  className={cn("rounded-md px-3 py-1.5 hover:bg-muted", active(n.href) && "bg-muted font-medium")}
                >
                  {n.label}
                </Link>
              ) : (
                <span key={n.href} className="cursor-not-allowed rounded-md px-3 py-1.5 text-muted-foreground/60" title="Coming next">
                  {n.label}
                </span>
              ),
            )}
          </nav>
          <span className="ml-auto text-xs text-muted-foreground">this computer only</span>
        </div>
      </header>
      <main className="mx-auto max-w-6xl px-6 py-8">{children}</main>
    </div>
  );
}
