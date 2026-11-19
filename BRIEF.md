# rentbook — Project Brief

> Input for writing `SPEC.md` and `CLAUDE.md`. Decisions here were made with the owner;
> treat them as requirements. Anything marked **Open** must be resolved with the owner
> during spec writing, not guessed.

## 1. Problem

A real-estate partnership owns three rental properties. Its books are kept quarterly in a
Google Sheet by hand:

1. Export CSVs from each bank account and credit card.
2. Paste them into the sheet; a vendor→category mapping table ("MO Map") categorizes rows;
   unmapped rows get a new mapping entry by hand.
3. Review every transaction, one by one, per property.
4. Quarterly totals roll into an annual summary tab.

Step 3 is the main time cost. The summary formulas are also fragile (several cells currently
show `#N/A` / `#REF!`), and money that crosses between properties is tracked by free-text
notes ("to WWQ1", "from WWQ1").

**Goal:** a local CLI that turns a quarter's raw exports into reviewed, per-property books,
so the owner only reviews what is new or uncertain.

## 2. Scope

**v1 (in):** one partnership, three properties, quarterly cycle.

| Code | Property | Notes |
|---|---|---|
| SP | Property A | own checking + own card |
| WW | Property B | own checking + own card; the card also carries one monthly landscaping charge for FK |
| FK | Property C | own checking |

Real property names and the account → property mapping live only in the gitignored
`private/config.yaml`. The repo uses codes and fake data.

**Out of v1:** personal accounts / Monarch Money (never mixed in), bank API connectors
(manual CSV export only, by owner choice), writing directly to Google Sheets (CSV export
first), partner capital/escrow movements, mortgage interest/principal split.

**Out of scope for now, but design for it:** a second partnership (one property, 11 units)
whose property manager collects rent through AppFolio. It is **not** planned or specced in
this project. The only requirement it puts on v1: entities, properties and accounts come from
config, so adding a second entity later is configuration plus a new importer, not a rewrite.
Don't build AppFolio support or abstractions for it.

## 3. Domain model

- **Entity** (partnership) → **Property** → **Accounts** (checking or card).
- Each account has a **default property**. Every transaction gets exactly one property.
- **Property override rules** beat the default. Known case: on WW's card, vendor
  `PACIFIC PROPERTY` is landscaping for both WW and FK, told apart **only by amount**
  (one fixed monthly amount each). Same vendor with an unknown amount → review queue, never a guess.
- **Categories** (from the existing sheet): Admin, Capital Expenditure, Cleaning and Janitorial
  Services, Income, Insurance, Landscaping, Management, Marketing & Advertising, Meals Expense,
  Mortgage Payment, Operating Supply, Property Tax, Repair & Maintenance, Utility, plus
  non-P&L types: Payment (card payment), Transfer, Due To/From Other Properties.
- **Ignore** flag: card payments and inter-account transfers are excluded from P&L but kept
  for reconciliation.
- **Period override**: a transaction can belong to a different month than it posted
  (e.g. note "For Dec 2025").

## 4. Inputs

Three formats cover all current accounts. Headers below are real; data is not.

| Format | Header row | Sign convention |
|---|---|---|
| Amex card | `Date,Description,Card Member,Amount` | **Verify** with fixtures: charges vs. payments |
| Chase card | `Card,Transaction Date,Post Date,Description,Category,Type,Amount,Memo` | charges negative |
| Chase checking | `Details,Posting Date,Description,Amount,Type,Balance,Check or Slip #` | debits negative |

- Normalize to one internal sign convention (money out = negative).
- Exports overlap between quarters → **re-importing must not duplicate** transactions.
- ACH descriptions are long and noisy (`ORIG CO NAME:… TRACE#:…`); matching is substring-based.
- New formats are added as config (column mapping), not new code where possible.

## 5. Categorization pipeline

For each transaction, in order:

1. **Property**: account default → property override rules.
2. **Category**: rules (description contains X → category). Seeded from the owner's MO Map
   (~95 rows, kept in `private/rules.yaml`; `examples/rules.yaml` in repo is fake).
   **Open:** precedence when several rules match (longest match? first match?).
3. **AI suggestion (optional, off by default)**: unmatched rows only, sent to the Claude API
   with **personal names redacted** (Zelle descriptions contain tenant names). Returns a
   category + confidence + short reason. Never sends account numbers.
4. **Review queue**: unmatched, low-confidence, or override-ambiguous rows. The owner's
   decision is saved and, if they choose, becomes a new rule.

Rules stay plain, human-readable files the owner can edit by hand.

## 6. Reconciliation

- **Card payments**: each card's "PAYMENT – THANK YOU" must match a payment out of a
  checking account (same amount, nearby date). Unmatched on either side → flagged.
- **Cross-property money**: ideally each property pays its own charges. When one property's
  account pays another's expense (e.g. SP checking paid WW's card; WW's card carried FK's
  landscaping), the report shows **who owes whom, how much, for which items**, and whether a
  settling transfer appears in the exports (settled / open).

## 7. Outputs

1. **Quarterly ledger per property**: CSV in the sheet's column layout
   (`Date, Description, Amount, Ignore, Notes, Source, Category`) so it pastes into the
   existing Google Sheet unchanged.
2. **Category totals** per property per quarter.
3. **Annual summary**: property × quarter × category, no formula errors.
4. **Due To/From report** and **unreconciled items** list.

## 8. Quality bar (the harness)

- **Fake fixture generator**: realistic fake CSVs in all three formats, including the hard
  cases above (same vendor/two properties by amount, period override, cross-property card
  payment, overlapping re-import, noisy ACH strings, unknown vendor).
- **Golden labels** for the fixtures; `rentbook eval` reports property accuracy, category
  accuracy, and review-queue rate.
- **Q3 2026 shadow comparison (primary acceptance test)**: Q3 is already done by hand in the
  owner's sheet. Run the tool on the original Q3 exports and diff its output against the
  sheet's SPQ3 / WWQ3 / FKQ3 tabs, row by row and by category total. Every difference is
  either a tool bug (fix it) or a mistake in the manual sheet (record it). Q1–Q2 are
  extra backtests afterwards. Runs only on the owner's machine; results never committed.
- `rentbook compare` (or equivalent) produces that diff: rows only in the tool, rows only in
  the sheet, and rows in both with a different property, category, or amount.
- Unit tests for every importer and rule edge case; CI runs tests, lint, and a secrets scan.

## 9. Privacy & repo rules (hard)

- Public repo. **No real financial data, ever**: no real CSVs, account digits, tenant or
  partner names, or real amounts.
- `private/` is gitignored and holds real exports, `config.yaml`, `rules.yaml`, the
  database, and backtest output.
- A pre-commit hook blocks any `.csv`/`.xlsx`/`.db` outside `testdata/` and runs a
  secrets scan.
- API keys only from environment variables.
- **The deployed demo only ever holds generated fake data.** Real books stay on the owner's
  machine (local CLI, or the web app run locally). Nothing real is deployed.

## 10. Tech

**Phases 1–3 (local CLI):**
- Go, single binary CLI.
- SQLite with a pure-Go driver, so there is no cgo.
- YAML config.
- Anthropic Go SDK for the optional AI step.
- GitHub Actions CI.

Keep dependencies few.

**Phase 4 (web product):**
- Go HTTP API.
- Postgres.
- Next.js + TypeScript review UI.
- Temporal for the quarterly-close workflow.
- Deployed to AWS.

**Architecture rule from day one:** the core (import, rules, categorization, reconciliation)
is a Go package with no knowledge of the CLI, HTTP, or which database is used. Storage sits
behind an interface: SQLite for local use, Postgres for the deployed app. The CLI and the
API are thin layers over the same core, so Phase 4 is new layers, not a rewrite.

## 11. Phases

| Phase | Delivers | Done when |
|---|---|---|
| 0 | Repo skeleton, guardrails (gitignore, hook, CI), fixture generator | CI green; hook demonstrably blocks a CSV commit |
| 1 | Import (3 formats, dedupe) → rules → ledger + totals export | Fixtures categorize per golden labels; **Q3 2026 shadow comparison matches the sheet**, or every diff is explained |
| 2 | Review queue, corrections → rules, optional AI step, `eval` | `eval` runs in CI on fixtures; AI off by default |
| 3 | Card-payment matching, Due To/From report, annual summary | Q1–Q3 2026 cross-property items reproduced from real data |
| 4 | Web product: Next.js review UI on a Go API + Postgres; quarterly close as a Temporal workflow (import → categorize → **wait for human review** → reconcile → export); public demo on AWS with generated fake data | A stranger can open the demo URL, review a fake quarter, and download the export; CI deploys on merge |

**Order matters:** Phases 1–3 ship first, and Q4 2026 is closed with the CLI before Phase 4
starts. Phase 4 is outlined in `SPEC.md` but specced in detail only when Phase 3 is done.

**Real-world milestones:** first prove the tool on Q3 2026 by comparing it against the manual
sheet. Then close Q4 2026 with the tool as the primary process, with the sheet only as the
destination for the exported results.

## 12. Open questions for spec writing

- Rule precedence and rule format (substring only, or also regex / amount ranges)?
- Quarter boundaries: some existing tab labels don't match their data. Confirm calendar quarters.
- Do any accounts besides WW's card occasionally carry another property's charges?
- Should "Due To/From" be a category on the row, or derived only in the report?
- Review UX: simple terminal prompts first, or a terminal UI?
- Phase 4, decide later: which AWS hosting service, Temporal Cloud vs. self-hosted, how
  the demo resets its fake data, and whether the demo needs any login.
