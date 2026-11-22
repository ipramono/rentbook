// Fails the build if any exported page has an inline script, an inline event
// handler or an external URL: the server's CSP (script-src 'self', no CDNs)
// would block it, and nothing may load from the internet (SPEC.md §17.3).
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";

const files = [];
const walk = (d) => readdirSync(d).forEach((f) => (statSync(join(d, f)).isDirectory() ? walk(join(d, f)) : f.endsWith(".html") && files.push(join(d, f))));
walk("out");
const problems = [];
for (const f of files) {
  const html = readFileSync(f, "utf8");
  for (const m of html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/g)) {
    const type = /type="([^"]+)"/.exec(m[1])?.[1];
    if (m[2].trim() && type !== "application/json") problems.push(`${f}: inline script`);
  }
  if (/\son[a-z]+="/.test(html)) problems.push(`${f}: inline event handler`);
  for (const m of html.matchAll(/(?:src|href)="(https?:\/\/[^"]+)"/g)) problems.push(`${f}: external URL ${m[1]}`);
}
if (problems.length) {
  console.error("CSP check failed:\n  " + problems.join("\n  "));
  process.exit(1);
}
console.log(`CSP check: ${files.length} pages, no inline scripts, handlers or external URLs`);
