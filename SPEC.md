# rentbook — Specification

Status: **draft for owner review** · Source: `BRIEF.md` + owner interview (2026-11-18)

`BRIEF.md` records the original requirements. This document is the build contract. Where they
differ, this document wins, and §15 lists every decision made during the interview.

All account labels, amounts and names in this document are **placeholders**. Real values exist
only in `private/`.

---

## 1. Goal and milestones

A local Go CLI turns a quarter's raw bank/card CSV exports into reviewed, per-property books for
one partnership with three properties. The owner reviews only what is new or uncertain.

| Milestone | Meaning |
|---|---|
| **M1 — Q3 2026 shadow comparison** | Run the tool on the original Q3 2026 exports. Every difference from the hand-made SPQ3/WWQ3/FKQ3 tabs is either fixed (tool bug) or recorded (sheet mistake). |
| **M2 — Q4 2026 close** | Q4 2026 is closed with the tool as the primary process. The sheet only receives pasted exports. |
| M3 | Q1–Q2 2026 backtests (extra confidence, after M1). |

## 2. Entities, properties, accounts

Config-driven (`private/config.yaml`; a fake `examples/config.yaml` is in the repo). Adding a
second entity later is config plus a new importer format, with no schema rewrite. AppFolio is
**not** built or abstracted in v1.

v1 shape (labels are placeholders):

| Account id | Type | Format | Owner property | Notes |
|---|---|---|---|---|
| `sp-checking` | checking | chase_checking | SP | pays `sp-card` |
| `sp-card` | card | chase_card | SP | paid only by `sp-checking` |
| `ww-checking` | checking | chase_checking | WW | pays WW's share of `shared-card` |
| `fk-checking` | checking | chase_checking | FK | pays FK's share of `shared-card` |
| `shared-card` | card | amex | WW (default) | carries WW charges **and** FK charges (currently FK's monthly landscaping) |

**FK's books are partial by design.** A property manager keeps FK's main books (rent and most
operating costs), and those statements are out of v1. rentbook covers only FK's own checking
account and FK's share of the shared card. The landscaping on the shared card starts in Q3
2026. A quarter with no FK activity (as in 2026 Q2) is normal. Reports label FK's totals
"partial (PM-managed)" so nobody mistakes them for a full P&L.

Config per account: `id`, `type` (checking|card), `format`, `default_property`, `source_label`
(the exact text written to the sheet's Source column, e.g. `"Chase 0001"`), `filename_globs`
(hint for detecting the account from a file name), and for cards `payers` (property → the
checking account that pays that property's share).

```yaml
# examples/config.yaml (fake)
entity: { code: DEMO, name: "Demo Partnership" }
properties:
  - { code: SP, name: "Property A" }
  - { code: WW, name: "Property B" }
  - { code: FK, name: "Property C" }
accounts:
  - id: shared-card
    type: card
    format: amex
    default_property: WW
    source_label: "Amex 00001"
    filename_globs: ["*amex*00001*.csv"]
    payers: { WW: ww-checking, FK: fk-checking }
  # ...
```

## 3. Domain model

**Transaction** (one row from an export, after normalization):

| Field | Notes |
|---|---|
| `key` | Dedupe key (§4.4). Stable identity used by decisions, compare and the DB. |
| `account_id` | |
| `date` | Transaction date (§4.3) |
| `amount_cents` | int64. **Money out is negative.** Floats are never used for money. |
| `description_raw` | Exactly as exported (used for Sheet export and compare) |
| `description_norm` | Upper-cased, whitespace collapsed (used for matching) |
| `property` | Exactly one. Who the income/expense economically belongs to. |
| `category` | One of §3.1 |
| `ignore` | Derived: `true` iff category is non-P&L (§3.1) |
| `period` | Accounting month (`YYYY-MM`). Defaults to `date`'s month; overridable. |
| `notes` | Generated + owner notes (§8.2) |
| `provenance` | `rule:<id>` · `decision` · `ai` · `default` · `unresolved`, plus the rule/AI reason |
| `review_status` | `ok` · `needs_review` (with reason codes) · `reviewed` |

Exports also carry columns the tool never stores, such as Amex `Account #`. They are dropped at
parse time. Amex `Card Member` is read only to map it to a short **alias** from config
`card_members` (name → alias, in the private config); only the alias is stored (`card_member`),
never the name, and it is never sent to AI or written to the context pack. A row whose card member
isn't listed keeps an empty alias and the import warns (without the name). Re-importing an export
fills in the alias on rows stored before it was read (owner decision 2026-11-25).

### 3.1 Categories

P&L: Admin, Capital Expenditure, Cleaning and Janitorial Services, Income, Insurance,
Landscaping, Management, Marketing & Advertising, Meals Expense, Mortgage Payment, Operating
Supply, Property Tax, Repair & Maintenance, Utility.

Non-P&L (always `ignore = true`, excluded from totals, kept for reconciliation): **Payment**
(card payment, both sides), **Transfer** (between accounts, including between properties),
**Security Deposit** (tenant deposits received and refunded: money held, a liability, not income
or expense; owner decision 2026-11-22), **Due To/From Other Properties** (only on generated
mirror lines, §6.3). Any part of a deposit the owner keeps (e.g. for damage) is Income. The
tool has no split or adjustment entry yet, so record a kept portion with a note for now.

Mortgage interest/principal split and partner capital/escrow movements are out of v1. Mortgage
Payment is booked as one amount.

### 3.2 Periods and quarters

- Calendar quarters: Q1 Jan–Mar, Q2 Apr–Jun, Q3 Jul–Sep, Q4 Oct–Dec. (The sheet's stale tab
  labels, such as Q3 marked "Jun - Jul", are sheet mistakes.)
- A row's quarter is the quarter of its `period`.
- **Period override**: set during review (e.g. posted Jan 2026, "For Dec 2025"). The row
  moves to that period. If that quarter is **closed** (`rentbook close 2025Q4`), the row is
  booked there anyway, a re-export of the closed quarter includes it, and the current quarter's
  report lists it under "posted late, belongs to 2025Q4" so the closed tab can be patched.

## 4. Import

### 4.1 Formats as config

Each format is a column mapping plus parsing options. A new bank format should need only config:

```yaml
formats:
  chase_checking:
    columns: { date: "Posting Date", description: "Description", amount: "Amount",
               balance: "Balance?", type: "Type?" }       # "?" = optional column
    date_layouts: ["01/02/2006", "1/2/2006"]
    sign: as_is                                         # debits already negative
  chase_card:
    columns: { date: "Transaction Date", description: "Description", amount: "Amount",
               type: "Type?" }
    date_layouts: ["01/02/2006"]
    sign: as_is                                         # charges negative
  amex:
    columns: { date: "Date", description: "Description", amount: "Amount",
               card_member: "Card Member?" }   # mapped to an alias via card_members
    drop: ["Account #"]                  # real export also has "Receipt"; never read
    date_layouts: ["01/02/2006"]
    sign: invert                                        # export: charges +, payments −
```

- Columns are matched **by header name**, never by position. (Real Chase checking exports differ
  in whether `Check or Slip #` is present.) Unknown extra columns are ignored, and a missing
  required column is an error.
- Chase card uses **Transaction Date**, not Post Date. This matches the existing sheet.
- Amounts are parsed into cents. A value that doesn't parse is an error that names the file and
  line. Malformed rows are never silently skipped.

### 4.1a Books start

Optional `books_start: YYYY-MM-DD` in the config. Rows dated before it are **skipped on import**
and reported as "N before the books start (skipped)", so a full-history bank export never
brings back older years. `rentbook trim` reports how many stored rows are dated earlier, per
account; `trim --yes` removes them together with their decisions, AI suggestions and flags, then
re-runs categorization. Back up the database first. A period override into an earlier month
(e.g. a January row booked to December) is still allowed; it then shows as a late item.

### 4.2 File → account

`rentbook import [--account <id>] <files…>`. Without `--account`, the file name is matched
against each account's `filename_globs`. Zero or multiple matches is an error. The detected
header must match the account's configured format, or import refuses.

### 4.3 Normalization

Sign is applied (money out negative), the description is normalized for matching (raw is kept),
and the date is parsed.

### 4.4 Dedupe

`key = sha256(account_id | date | amount_cents | description_norm | n)`, where `n` is the
1-based occurrence of the `(account, date, amount, description_norm)` tuple **within that file**.
Two genuinely identical charges on one day get `n=1` and `n=2` and both survive. Re-importing an
overlapping export produces the same keys and adds nothing. Import reports: rows read, new,
already present.

Where a `Balance` column exists, import also checks that consecutive balances agree with the
amounts and warns on gaps, which catch missing rows between exports.

## 5. Categorization pipeline

Runs after every import and on demand (`rentbook categorize`). For each transaction:

1. **Decision**: a saved owner decision for this `key` beats everything.
2. **Property**: account `default_property`, then property rules (§5.2).
3. **Category**: category rules (§5.1).
4. **AI suggestion** (Phase 2, off by default): only for rows still without a category (§5.4).
5. **Review queue**: no category, AI confidence below threshold, rule conflict, property
   ambiguous, or payment/transfer counterpart missing (§7).

### 5.1 Rules file (`private/rules.yaml`; fake `examples/rules.yaml` in repo)

Plain, hand-editable YAML, seeded from the owner's MO Map (~95 substring → category rows).

```yaml
category_rules:
  - id: ledgerly                 # optional; auto-generated from match if absent
    match: "LEDGERLY"            # case-insensitive substring of description_norm
    category: Admin
  - match: "ZELLE PAYMENT FROM"
    direction: in              # in | out
    category: Income
  - regex: "ONLINE TRANSFER (TO|FROM) CHK"
    category: Transfer
  - match: "PAYMENT TO CHASE CARD"
    account: sp-checking       # limit to account(s): string or list
    category: Payment
  - match: "COUNTY TREASURER"
    amount: { min: -5000.00, max: -1000.00 }   # or exact: amount: -1234.56
    category: Property Tax
```

Conditions: exactly one of `match` (substring) or `regex` (RE2, case-insensitive), plus
optional `account`, `card_member` (alias from `card_members`; one or a list), `direction`,
`amount` (exact or min/max, signed). All conditions must hold.

**Precedence: longest match wins.** Among matching rules, the winner has the longest matched
text (the literal for `match`, the matched span for `regex`). Ties go to the rule with more
conditions. A remaining tie between rules with **different** categories sends the row to review
with reason `rule_conflict`. File order never matters.

`rentbook rules check` lints the file: invalid regex, unknown category/account, exact duplicate
patterns with different categories (an error), and rules that matched nothing in the last N
quarters (info).

### 5.2 Property rules

Same matcher as category rules, but they set `property`. Amount-split vendors use `by_amount`:

```yaml
property_rules:
  - match: "GREENLEAF"
    account: shared-card
    by_amount:                 # amount → property
      "-150.00": WW
      "-120.00": FK
    tolerance: 5%              # optional window per amount: "5%" or "2.50"; default exact
    # outside every window → review (reason: property_ambiguous); never guessed
```

`tolerance` absorbs small drift such as sales-tax changes. The nearest amount within its window
wins, and the result is marked approximate, with the reason kept for review and Notes. A rules
file whose windows for **different** properties overlap is rejected at load time, so a charge can
never fall into two windows. An opposite-sign amount (a refund) never matches a charge.

The same vendor on a different account (e.g. on `sp-card`) does not match this rule, so the
row keeps that account's default property.

### 5.3 Review (`rentbook review [--quarter 2026Q3]`)

Line-based terminal prompts, one row at a time, with no TUI dependency. Each row shows the
account, date, amount, description, the suggested property/category with provenance, and the
review reasons. Single-key actions:

- **a**ccept suggestion · **c**ategory (pick from list) · **p**roperty · **m** set period month ·
  **n**ote · **s**kip · **q**uit (progress is saved after every row)

After a correction, the tool **proposes a rule**. It cleans the description into a candidate
substring (strips ACH noise such as `ORIG ID:`, `TRACE#:`, `EED:`, ref/confirmation codes and
trailing digits) and adds `account`/`amount`/`direction` conditions when they are needed to
avoid conflicts. Before asking, it previews the impact: how many other stored transactions the
rule would decide and how many would change. Rules added mid-session apply to the rest of the
queue, and the whole pipeline re-runs when the session ends. The owner accepts, edits (the
pattern must appear in the description) or declines. Accepted rules are appended to
`private/rules.yaml` with a comment carrying the date. Declined means the correction is a
one-row **decision** only.

Accepting a row stores the decision **explicitly** (the shown property and category, plus any
period or note), so later rule edits never silently change a reviewed row. Fields the owner never
set stay empty in the decision and remain rule-driven. `rentbook categorize` re-runs the pipeline
over every stored transaction after rule edits; decisions always win.

Decisions are stored in the DB, keyed by `key`. `rentbook decisions export` dumps them to YAML
for backup.

`rentbook review --all` also walks rows that are already categorized, for a full pass during
the M1 comparison.

### 5.4 AI suggestion (Phase 2, optional, off by default)

- Runs only via `rentbook suggest`, and only when `ai.enabled: true` is in the config.
  Credentials come from the Anthropic SDK's standard resolution (`ANTHROPIC_API_KEY`, or a
  profile from `ant auth login`). Config never holds secrets.
- **`rentbook suggest --dry-run`** prints the exact redacted JSON that would be sent and sends
  nothing. It works even while the AI step is off.
- **Fail closed:** `suggest` refuses to run without `private/denylist.txt`.
- Model `claude-opus-5-5` by default (`ai.model`), low effort (a short classification), with a
  strict JSON schema answer (`category` from the allowed list, `confidence`, `reason`).
  Server-side refusal fallback (`fallbacks: "default"`) is on by default (`ai.fallbacks: false`
  turns it off). Row cap per run: `ai.max_rows` (default 50).
- **Eligible rows:** only those whose sole review reason is `no_rule`. Rows with an owner
  decision, a rule tie, an ambiguous property, or an existing saved suggestion are never sent.
- **What is sent:** the redacted description, direction (in/out), an amount *range* (never the
  exact amount), account type (checking/card), the property code, and the category list.
  **Never** account ids or labels, account digits, balances, or the raw description.
- **Redaction** (`internal/redact`), applied before anything leaves the process:
  1. Zelle counterparty → `<PERSON>`, unless it reads as a business (LLC, INC, REPAIR, HVAC,
     …). ACH `IND NAME` → `<NAME>`. `ORIG ID`/`IND ID`/`TRACE#`/`EED`/`DESC DATE` values → `<ID>`.
     Mixed letter-digit codes of 6+ characters → `<REF>`. Digit runs of 4+ → `<NUM>`.
  2. **Deny-list guard:** if any `private/denylist.txt` entry is still present in the payload,
     the row is not sent. Messages report the entry's line number only, never the entry itself.
- Answers are **saved** (`ai_suggestions` table), so re-running the pipeline never calls the API
  again for the same row. Precedence: decision > rules > AI. An AI answer never resolves a rule
  tie. At or above `ai.threshold` (default 0.9) the category is applied with source `ai:<model>`
  and counted in `status`. Below it, the row goes to review (reason `ai_low_confidence`) with the
  suggestion pre-filled, so pressing `a` accepts it.
- AI calls sit behind `ai.Suggester`. Tests use fakes and a local fake server; CI never calls
  the API. A privacy test builds the payload for every fixture transaction and asserts that no
  fake name, account digits, 4+ digit run or exact amount survives.

## 6. Cross-property money

### 6.1 Principle

`property` is the economic owner. The **payer** is the property whose money moved:

- Checking row: the payer is the account's owner property.
- Card charge: paid indirectly. The payer is whichever property's checking account makes the
  payments covering it (§6.2).

The Due To/From category is **never** assigned by rules or the owner. It is derived.

### 6.2 Due To/From derivation (Phase 3)

Entries, each `(date, owed_by, owed_to, amount, reason, item keys)`:

1. **Checking pays another property's expense**: a checking row with `property ≠ account owner`
   creates "`property` owes `owner` |amount|". It works the other way for income received into
   another property's account.
2. **Card shares**: for each card and property P, keep running totals since the start of the
   data: `charges(P)` = P's charges on the card, `paid(P)` = payments to the card from P's
   checking account(s).
   - `paid(P) < charges(P)`: P's share is **unpaid card balance**. It's reported as "P: $X unpaid
     on <card>", but it is **not** a due-to/from. This covers the normal lag where September
     charges are paid in October.
   - `paid(P) > charges(P)`: P covered someone else's share. A payment pays a **statement**,
     so it first covers charges from before the month it was made in, then newer ones. Within
     each tier it covers the payer's own charges first. Then, if what's left **exactly equals
     the sum of one other property's oldest unpaid charges**, it pays those (for example, SP
     paying exactly WW's July share while August charges are already posting). Otherwise it
     covers the other properties' **oldest unpaid charges**. Each case creates "Q owes P $X"
     entries that list the charges covered. This covers SP checking paying WW's share, or WW paying the whole
     shared card.
   - An unpaid share older than `stale_unpaid_days` (default 60) is flagged in `status` and the
     unreconciled report.
   When each property pays its own share, this produces no due-to/from entries.
3. **Settlement**: a `Transfer` between two properties' checking accounts reduces the balance
   between them. The owner can mark such a transfer **not a debt** (owner decision 2026-11-26,
   e.g. a reused account swept of a sold property's cash): it is an explanation on one of its
   rows, the entry stays listed with the note, and it counts toward no balance. Only transfers:
   card shares and paid-for entries follow from rows, and a wrong one is fixed on the rows.

The report shows, per property pair: the opening balance, new items (listed), settlements, and
the closing balance, marked **settled** (0 within tolerance) or **open**.

### 6.3 How it appears in the ledger export

- The row appears in **its property's** ledger with its real category. Source is the paying
  account's label, and Notes gets e.g. `Paid by SP (Chase 0001)`.
- The **payer's** ledger gets a generated mirror line with the same date, description and
  amount, category `Due To/From Other Properties`, `Ignore = TRUE`, and Notes `For WW:
  Repair & Maintenance`. Mirror lines are flagged `generated` so `compare` can show them
  separately.
- Card charges on the shared card appear in the ledger of the property they belong to (WW or FK).

## 7. Reconciliation (Phase 3)

**Card payments**: every card-side `Payment` row must match exactly one checking-side
`Payment` row with the same absolute amount, a date within ±5 days (configurable), and a
checking account allowed to pay that card (`payers`). Matching is one-to-one, nearest date
first. The result is a list of unmatched rows on either side, and of payments made from an
account that isn't a designated payer (which also feeds §6.2).

**Cancelled or returned payments**: before matching, a `Payment` row and a later (or
same-day, up to the same ±5 days) `Payment` row on the **same account** with the opposite
sign and the same amount are paired as a reversal (for example a checking payment and the
bank's "Cancelled" row). Both are set aside: they net to zero, and neither is reported as
unmatched. Nearest date pairs first, so a payment made again after a cancellation still
matches its card side. Reconcile shows how many were set aside.

**Transfers**: `Transfer` rows between two configured accounts are paired the same way.
Unpaired transfers are flagged.

Unreconciled items appear in `rentbook reconcile` and in `unreconciled.csv`. They don't block
export or close, but `rentbook close` warns about them. `close` **refuses** while rows in the
quarter still need review (`--force` overrides). Closing is idempotent and keeps the first close
date, which `status` shows. A later export lists rows posted in its quarter that belong to a
closed one in `late-items.csv`.

## 8. Outputs

All outputs go to `private/out/<YYYYQn>/` (fixtures: `testdata/out/` in tests).

### 8.1 Ledger CSV per property per quarter: `SP-2026Q3.ledger.csv`

These are paste-ready rows only, starting at the sheet's first data row. Columns and formats
match the existing tabs exactly, and are configurable as a "sheet profile":

| Column | Format |
|---|---|
| Date | `MM/DD/YYYY` (the period-override row keeps its real date; Notes explains) |
| Description | `description_raw` |
| Amount | `-$1,234.56` / `$1,234.56` |
| Ignore | `TRUE` / `FALSE` |
| Notes | §8.2 |
| Source | account `source_label` from config (normalized, so no "Chase0909" vs "Chase 0909") |
| Category | category name |

Rows are sorted by date, then account, then amount. No header, preamble or totals block: paste at
cell **B5** of the tab (column A is the sheet's blank "Monthly" column), and the sheet's own
formulas keep working. `export` refuses while rows in the quarter still need review; `--force`
exports anyway with those rows' Category left blank. A property with no rows in a quarter still gets its ledger file
(header only) and an all-zero totals file. That's not an error.

Properties can carry `scope: partial` plus a label in config (FK: PM-managed). Totals and the
annual summary then print that label next to the property.

### 8.2 Notes content

Joined with `; ` in this order: period override (`For Dec 2025 (posted 01/05/2026)`), then
cross-property link (`Paid by SP (Chase 0001)`, `Transfer to SP`, `For WW: Utility`), then the
owner's review note. There is no "NEW" marker.

### 8.3 Other outputs

- `…totals.csv`: per property, per quarter, P&L category → sum. Every category is listed, with 0
  rather than blank.
- `annual-<YYYY>.csv` (`rentbook report annual --year Y`): one row per property and P&L
  category, columns Q1–Q4 and Total, plus a Net row per property. Partial-scope properties carry
  their label. It's generated from the DB, so it has no formulas and can't hit `#REF!`. Quarters
  with rows still needing review are warned about.
- `due-to-from.csv` and a terminal summary (§6.2).
- `unreconciled.csv` (§7) and `late-items.csv` (§3.2).

## 9. Shadow comparison (`rentbook compare`, Phase 1)

**Input**: the owner downloads each hand-made tab (File → Download → CSV) into
`private/sheet/2026Q3/{SP,WW,FK}.csv`. The parser finds the header row (the first row containing
`Date`, `Description`, `Amount`), reads only the seven ledger columns, skips the preamble and the
`J:K` totals block, and treats the tab name as the property. It also skips formula-only rows,
meaning rows with no Date and no Amount, such as rows whose Category shows `NOT FOUND / ERROR`,
so an empty tab reads as zero rows. No Google API and no credentials.

**Row matching**: pass 1 pairs rows with the exact same amount and dates within ±3 days, closest
date first, then the most similar description. Pass 2 pairs leftover rows with dates within ±3
days and descriptions at least 60% alike (word overlap, ignoring reference numbers and ACH field
labels such as `ORIG CO NAME`/`TRACE#`) and reports them as "amount differs". Matching is
deterministic. Identical twin rows pair one-to-one.

**Report** (`private/backtest/2026Q3/compare.md` + `.csv`):

- rows only in the tool · rows only in the sheet · ambiguous matches
- matched rows that differ in **property** (tab), **category**, **amount**, **ignore**, or
  **period**
- category totals per property, tool vs. sheet, with the delta
- **informational** (shown, never need a verdict): date shifts within the ±3-day window (e.g. a
  sheet that used a card's Post Date) and Source label spelling (spacing is ignored entirely)
- generated mirror lines (§6.3, Phase 3) reported separately, not as diffs

Each diff has a stable 8-character id. `compare.md` lists diffs by kind plus the category totals;
`compare.csv` has one line per diff.

**Explanations**: `private/backtest/2026Q3/explanations.yaml` maps a diff id to
`tool_bug` / `sheet_mistake` / `accepted` plus a note. `compare` shows which diffs are still
unexplained. **M1 is done when there are zero unexplained diffs** and every `tool_bug` is fixed.

### 9.1 Adopting a hand-made quarter (`rentbook adopt-sheet`)

For quarters already done by hand (owner request 2026-11-23, Q1 2026), the same matching as
`compare` turns the sheet into **owner decisions**: category from the sheet, property from the
tab, and the sheet's Notes. **The sheet wins** over rules (owner choice), but rows the owner
already decided in rentbook keep that decision. Never adopted: Due To/From (always derived),
rows whose amounts differ between sheet and bank, rows with no category, and rows only on one
side (listed for `compare`). It previews by default and saves only with `--yes`; running it
again finds nothing new. A row placed on another property's tab becomes that property's item
paid from the original account, so who-owes-whom and mirror lines follow automatically.

## 10. CLI surface

```
rentbook init                          create private/ skeleton + DB from examples
rentbook import [--account id] FILES   import + categorize
rentbook categorize [--quarter Q]      re-run pipeline (after rule edits)
rentbook review [--quarter Q] [--all]  line-prompt review, with rule proposals
rentbook suggest [--dry-run]           optional AI suggestions for rows no rule matched
rentbook status [--quarter Q]          counts: new, needs review (by reason), ai-applied, unreconciled
rentbook rules check                   lint rules
rentbook export --quarter Q            ledger + totals CSVs
rentbook reconcile --quarter Q         card payments, transfers, due-to/from   (Phase 3)
rentbook report annual --year Y        annual summary                          (Phase 3)
rentbook close --quarter Q             mark closed; warn on open items
rentbook compare --quarter Q           shadow comparison vs. sheet CSVs
rentbook eval [--fixtures dir]         accuracy vs. golden labels              (Phase 2)
rentbook fixtures gen --seed N --out D fake CSVs + golden labels
rentbook decisions export              decisions → YAML
```

Global flags: `--config` (default `private/config.yaml`) and `--db` (default
`private/rentbook.db`). The tool refuses to run against `private/` paths when
`RENTBOOK_DEMO=1`, as a guard for Phase 4.

## 11. Architecture

```
cmd/rentbook/          main: wires config, store, core, CLI
internal/cli/          flag parsing, prompts, printing        (thin)
internal/core/         domain types, Money, Period, Category
internal/importer/     format-config-driven CSV parsing, normalization, dedupe keys
internal/rules/        rule loading, matching, precedence, lint, rule proposal
internal/categorize/   pipeline (§5) over a Store
internal/reconcile/    payment matching, transfers, due-to/from
internal/report/       ledger/totals/annual/due-to-from builders
internal/sheet/        sheet profile: export formatting, tab-CSV parsing, compare
internal/redact/       redaction + deny-list guard
internal/ai/           Suggester interface + Anthropic implementation
internal/store/        Store interface (+ in-memory fake for tests)
internal/store/sqlite/ SQLite implementation, embedded migrations
internal/fixtures/     deterministic fake data + golden labels
```

**Dependency rule (enforced by a test that inspects `go list -deps`)**: `core`, `importer`,
`rules`, `categorize`, `reconcile`, `report`, `sheet` and `redact` must not import `cli`,
`store/sqlite`, `ai`'s Anthropic implementation, `net/http`, or any database driver. They get
storage and AI only through interfaces. The CLI now, and the HTTP API in Phase 4, are thin
layers over these packages.

**Storage**: the `Store` interface covers transactions, import batches, decisions, closed
quarters and reconciliation links. It's implemented with SQLite via a pure-Go driver
(`modernc.org/sqlite`, no cgo). Migrations are plain SQL embedded with `embed`. Postgres comes
in Phase 4 behind the same interface.

**Dependencies (complete list for Phases 1–3)**: Go standard library, `modernc.org/sqlite`,
`gopkg.in/yaml.v3`, `github.com/anthropics/anthropic-sdk-go/v2`. The SDK brings its own
indirect dependencies (OpenTelemetry, a JSON-schema generator and others). They are compiled
only into `internal/ai/anthropic`, which the CLI wires in. The CLI uses stdlib `flag` with
subcommand dispatch. Any other direct dependency needs owner approval.

## 12. Fixtures, golden labels, eval

`rentbook fixtures gen --seed 1` deterministically writes fake CSVs for the five fake accounts in
`examples/config.yaml`, covering Q1–Q3 2026, in the three real header formats (including the Chase
checking variant without `Check or Slip #`). It also writes `golden.csv`, keyed by
**`file:line`** (not the dedupe key, so labels don't depend on importer internals). Each row
has: `txn_id` (the same for a transaction that appears in two overlapping exports, which lets
`eval` check dedupe), property, category, ignore, period, expected_review + reason,
`via_decision`, `phase` (earliest phase expected to get the row right), and the hard-case tag.
The importer records each row's source file and line, and `eval` joins on that. The generator
also writes `decisions.yaml`, the owner review answers (period override, one-off property
reassignment) that `eval` replays, since no rule can know them. Generated output is committed under
`testdata/fixtures/`, and a test checks that regeneration is byte-identical.

**Golden labels come from the generator, never from rules.** The generator decides each row's
true property and category when it creates the row. `examples/rules.yaml` is written
independently and deliberately leaves some vendors uncovered, so the expected-review cases are
real and `eval` measures the rules instead of repeating them.

Volume is realistic: roughly 20–80 rows per account per quarter, Q1–Q3 2026. Phase 3 adds
`golden-crossprop.csv` with the expected due-to/from, unpaid-share and payment-match results
for the same data.

The required hard cases, each with at least one golden row:

- one vendor on the shared card split WW/FK by exact amount, plus one unknown amount (→ review)
- the same vendor on `sp-card` (→ SP, unaffected by the split rule)
- a period override across a closed quarter
- a cross-property expense paid from another property's checking account
- a card payment from a non-designated payer
- shared-card payments from both payers, including a short payment
- card charges at quarter end paid next quarter (→ unpaid, no due-to/from) and one payer
  covering the whole shared card (→ due-to/from listing the covered charges)
- overlapping exports across quarter boundaries (re-import adds 0)
- two genuinely identical same-day charges (both kept)
- long noisy ACH descriptions, and Zelle in/out with fake person names
- an unknown vendor (→ review)
- a rule-precedence case where a longer match overrides a shorter one, plus a conflicting tie
- Amex sign inversion, plus mixed padded/unpadded checking dates
- a property with zero rows in one quarter (header-only ledger, zero totals)

Fake names, account digits and amounts come from fixed fake lists. They must never resemble real
data.

`rentbook eval` reports property accuracy, category accuracy (on rows not expected in review),
review-queue rate, and the false-confident rate (rows auto-categorized wrongly). CI fails if
property or category accuracy on fixtures is < 100% or the false-confident rate is > 0 with AI off.

## 13. Privacy and guardrails (hard rules)

- Public repo. **No real financial data, ever**: no real CSVs, account digits, tenant/partner
  names, real amounts, or property names/addresses. This also applies to tests, fixtures, docs,
  commit messages, issues and PR text.
- `private/` is gitignored and holds real exports, sheet CSVs, `config.yaml`, `rules.yaml`,
  `denylist.txt`, the DB, `out/` and `backtest/`.
- **Pre-commit hook** (`.githooks/pre-commit`, enabled by `make hooks` →
  `git config core.hooksPath .githooks`):
  see §14.1 for the exact checks. It fails closed if `gitleaks` is missing. A `commit-msg`
  hook applies the same private deny-lists to commit messages.
- **Deny-lists** (all in `private/`, all read by both hooks and the AI step):
  `denylist.txt` is kept by the owner for what isn't in the data (addresses, partners, new
  tenants). `denylist.auto.txt` is **regenerated on every import** from config (partnership,
  property names, account digits) and transactions (Zelle counterparties that are people, with
  reference codes stripped; ACH `IND NAME` values, cut at numbers; account numbers referenced
  in descriptions such as `CHK ...1234` or `ending in 1234`). Entries already covered by the
  owner's list, or containing a shorter generated entry, are left out. `denylist.allow.txt`
  holds the owner's exceptions. Each import reports `N automatic entries (k new)`, and
  `rentbook denylist` shows the generated list. PR descriptions and issues
  can't be hooked; whoever writes them checks them against the deny-list first.
- CI runs `go test ./...`, `go vet`, `golangci-lint`, `gitleaks` over the full history, the
  dependency-rule test, and `rentbook eval` on fixtures.
- API keys come only from environment variables. Config never holds secrets.
- The Phase 4 demo only ever holds generated fake data.

## 14. Phases and exit criteria

| Phase | Delivers | Done when |
|---|---|---|
| 0 | Repo skeleton, guardrails, CI, fixture generator + golden labels (§14.1) | See §14.1 exit criteria |
| 1 | Importer (3 formats, header-name mapping, dedupe), rules (§5.1–5.2), categorize, decisions, minimal `review`, `export`, `compare`, `rules check`, MO Map → `rules.yaml` seeding | Fixtures match golden labels; **M1: Q3 2026 comparison has zero unexplained diffs** |
| 2 | Full review UX with rule proposal, AI suggester + redaction, `eval` in CI, `status` | `eval` runs in CI; AI off by default; redaction tests cover every pattern and the deny-list guard |
| 3 | Payment matching, transfers, due-to/from, annual summary, `close`, late items | Q1–Q3 2026 cross-property items reproduced from real data; **M2: Q4 2026 closed with the tool** |
| 4a | Local review UI: Go HTTP API + embedded Next.js UI over the same core, real data on the owner's machine only (§17) | See §17.8 |
| 4b | Deployed product: Postgres store, Temporal close workflow, public AWS demo with generated fake data (outline, §16) | Specced after 4a |

Phase 1 needs a minimal review, enough to resolve Q3 rows; the full review flow is Phase 2.

### 14.1 Phase 0 in detail

**Repo basics**
- `go.mod` with module path `github.com/ipramono/rentbook` and Go pinned to the
  latest stable release when Phase 0 starts (same version in `go.mod` and CI).
- MIT `LICENSE`. A short `README.md` covering what the tool is, the no-real-data rule, and `make hooks`.
- `.gitignore`: `private/`, build output, and `*.db`, `*.sqlite`, `*.csv`, `*.xls*`, `*.ods`,
  `*.ofx`, `*.qfx`, `*.pdf`, with `testdata/**` re-included.
- `examples/config.yaml` and `examples/rules.yaml` (fake), plus `examples/denylist.txt`
  documenting the format with fake entries.

**Binary**: `rentbook version` and `rentbook fixtures gen` only. Config loading covers just what
the generator needs (entity, properties, accounts, formats). Full validation is Phase 1.

**Fixture generator**: as §12, with every hard case present in the data. Golden labels cover
property, category, ignore, period and expected_review; cross-property goldens come in Phase 3.

**Pre-commit hook** (`.githooks/pre-commit`, POSIX `sh`, no dependencies except `gitleaks`):
1. Blocks staged files with `.csv .xls .xlsx .ods .ofx .qfx .pdf .db .sqlite` outside
   `testdata/`.
2. Blocks any staged path under `private/`.
3. Runs `gitleaks protect --staged`. **If `gitleaks` is missing, the hook fails** with install
   instructions (`brew install gitleaks`). It never skips silently.
4. If `private/denylist.txt` exists, blocks staged additions that contain any entry
   (case-insensitive). This check is local only, because CI has no `private/`.

**Hook test** (`scripts/test-hook.sh`, run by `make test-hook` and in CI): it creates a temporary
repo, installs the hook, and asserts that each of these is **rejected**: a CSV outside
`testdata/`, a PDF, a file under `private/`, a fake API key, and a deny-listed word from a
temporary deny-list. It also asserts that a CSV inside `testdata/` and a normal `.go` file are
**accepted**.

**CI** (`.github/workflows/ci.yml`, Ubuntu, pinned action and tool versions, on push and PR):
`go vet` · `go test ./...` · `golangci-lint` · `gitleaks detect` over the full history ·
`make test-hook` · regenerate fixtures and `git diff --exit-code testdata/` · the dependency-rule
test (it passes trivially until the core packages exist). `eval` is added in Phase 2.

**Makefile**: `hooks`, `test`, `lint`, `test-hook`, `fixtures`, `check`. `check` runs everything
CI runs that works locally, and it includes `eval` only from Phase 2.

**GitHub** (after the first push, with owner confirmation): branch protection on `main` requiring
CI to pass, with no direct pushes.

**Exit criteria**
- CI is green on a PR.
- `make test-hook` passes locally (macOS) and in CI.
- `make fixtures` is byte-identical on rerun.
- `golden.csv` contains at least one row for every hard case in §12.
- `make check` passes on the owner's machine with `gitleaks` installed.

## 15. Decisions from the owner interview (2026-11-18)

| Topic | Decision |
|---|---|
| Rule precedence | Longest match; then more conditions; a remaining conflicting tie → review |
| Rule format | substring or regex, plus optional account, card member alias, direction, amount exact/range |
| Quarter date | Calendar quarters by transaction date (Chase card: Transaction Date) |
| Late items | Booked in the override period; flagged if that quarter is closed |
| Cross-property carriers | Known: shared card (WW+FK) and cards paid from another property's checking. One-offs possible anywhere, so review can reassign property. Q3 will confirm. |
| Card ownership | SP card paid by SP checking only. Shared Amex: WW's share paid from WW checking, FK's from FK checking. |
| Due To/From | Derived in the report; mirror line in the payer's export |
| Amount split tolerance | `by_amount` takes an optional `tolerance` (percent or fixed). Nearest amount within its window wins and is marked approximate; outside every window goes to review. Overlapping windows for different properties are a load error. (Owner, 2026-11-21: tax drift makes exact amounts brittle.) |
| Session summary (2026-11-23) | On screen + "Copy as text": decisions, rules added, open flags, totals changed; since server start, in memory only. |
| Reconcile screen (2026-11-23) | View only, plus per item "Open in Review" and "Mark as explained" (note, undoable, still shown). Who-owes-whom entries link to the rows behind them in any quarter, and a transfer between properties can be marked "not a debt" with a note (2026-11-26). No manual "record settlement": debts are settled with real transfers between checking accounts. |
| Export & close (2026-11-23) | Copy the row block only per property tab (paste at B5), no totals block. Closing locks the quarter's rows (no edits; rules don't change them); "Reopen quarter" unlocks and is recorded. |
| Ask Claude with book context (2026-11-22) | Card questions include the 5 most similar past transactions and the house notes; "Context for Claude Project" exports the whole 2026 book redacted for a Claude Project. Deny-listed terms in bank data are masked as <PRIVATE>; in owner-typed text they refuse. |
| Ask Claude at no per-use cost (2026-11-22) | Default is "Copy for Claude": paste the redacted text into the Claude app (subscription); paste the answer back to apply it. The API Send stays optional. |
| Ask Claude in review (2026-11-22) | Per-card chat: explanation + suggested category/property, "Apply to card", follow-ups; redacted, deny-list on the owner's text too, preview always available, sending only when AI is enabled. |
| Security deposits (2026-11-22) | New non-P&L category **Security Deposit** (Ignore=TRUE) for deposits received and refunded; a kept portion is Income. No automatic rule (refunds usually go to a tenant's name). |
| Books start (2026-11-22) | Owner set the books to start 2026-01-01: earlier rows are skipped on import and the 2024–2025 rows already stored were removed with `rentbook trim --yes`, after a database backup. |
| Card payment allocation | A payment covers earlier-month charges before same-month ones (statement); within that, the payer's own share first, then the one property whose oldest charges it exactly sums to, otherwise oldest-first (found by the Phase 3 fixtures, 2026-11-21) |
| Card timing | Running totals per property per card. Underpaid = unpaid balance (not a debt); overpaid = covered another property's oldest unpaid charges. Stale unpaid > 60 days flagged. |
| Review UX | Line prompts; rule proposals the owner confirms |
| Dedupe | Hash + in-file occurrence count; balance continuity check |
| File → account | `--account` or filename globs; header must match format |
| Amex sign | Export has charges +, payments −, so inverted on import (confirmed from the sheet) |
| Ignore | Every non-P&L category → `TRUE` (the sheet's `FALSE` on transfers is a sheet inconsistency) |
| Notes | Owner notes, cross-property links, period overrides; no NEW marker |
| Export | Paste-ready rows only; Source labels normalized from config |
| Compare input | Tab CSV downloads into `private/sheet/` |
| Compare matching | Amount exact, date ±3 days, then description similarity *(default chosen by Claude; owner did not answer)* |
| AI redaction | Patterns + deny-list guard; minimal fields sent |
| Decisions storage | SQLite, exportable to YAML |
| Phase 4 | Deferred; open items listed only |
| Phase 4a (2026-11-22) | Start a local UI before the Q4 close; no separate October CLI test. Screens: overview, drag & drop import, one-card review (filter for all rows) with inline rule proposals and an AI button, reconcile, export (copy tab-separated rows to paste at B5, plus CSV) and close. `rentbook serve` with the UI embedded, localhost only, laptop/desktop, Tailwind + shadcn/ui. Postgres/Temporal/AWS moved to 4b (§17). Partners review together over Zoom screen share (no separate partner access in 4a), helped by a "discuss on call" flag and a session summary. |
| M1 result (2026-11-21) | Q3 2026: 76/76 rows match on property, category, amount, Ignore; all category totals equal. Info only: sheet's Ink card label typo ("2328") and Post Date on 6 Ink rows. |
| FK scope | A property manager keeps FK's main books (out of v1). rentbook covers FK checking + FK's shared-card share (landscaping from Q3 2026). Empty quarters are normal (2026 Q2), and FK totals are labelled partial. |

## 16. Open items

- **Phase 3 exit on real data:** reproduce Q1–Q2 2026 cross-property items. This needs those
  quarters' card exports, rules for older inter-account transfers, and the Q1/Q2 tabs as CSV.
- **Phase 4b** (outline): Postgres `Store` behind the same interface; the quarterly close as a
  Temporal workflow (import → categorize → wait for human review → reconcile → export); public
  AWS demo with generated fake data only; CI deploys on merge. **To decide before 4b:** AWS
  hosting service, Temporal Cloud vs. self-hosted, demo data reset, demo login, e2e browser
  tests.

## 17. Phase 4a: local review UI

**Owner decision (2026-11-22):** start the UI before the Q4 2026 close, not after it as the
brief planned. Accuracy is already proven on Q3 2026 (§9 M1, 76/76), and the Phase 3 logic
passes against the fixtures. A separate October CLI test was judged unnecessary; October
data is the UI's first real input. The Q4 close (M2) happens in the UI in January.

### 17.1 Scope

In: a browser UI for the whole quarterly workflow, running **on the owner's Mac only**, over
the existing core and SQLite store. Out (Phase 4b): Postgres, Temporal, AWS, any deployment,
login, LAN access, phone layouts.

### 17.2 Architecture

```
rentbook serve [--port 8787] [--no-open]
  └─ internal/api      HTTP + JSON handlers: thin, like internal/cli (no business logic)
  └─ internal/webui    embedded static UI (go:embed)
web/                   Next.js + TypeScript, static export (output: "export"),
                       Pages Router (no inline scripts, so the CSP can stay
                       `script-src 'self'`), Tailwind + shadcn/ui; built by
                       `make web` into internal/webui/dist
```

- One process and one command. `serve` opens the browser. There's no Node at runtime: Node is
  needed only to build the UI.
- The API calls the same packages as the CLI (`importer`, `categorize`, `rules`, `reconcile`,
  `report`, `sheet`, `ai`, `redact`) and uses `store.Store`. The dependency-rule test is
  extended so core packages never import `internal/api`.
- `go build` and `go test` work **without Node**: `internal/webui/dist` holds a committed
  placeholder page. The real build output is gitignored. CI runs `make web` (install, type-check,
  lint, build) before the Go build.
- Defaults are the same `private/` paths as the CLI (config, rules, DB, deny-lists).

### 17.3 Local-only security (real financial data)

- **Listens on `127.0.0.1` only.** It refuses requests whose `Host` isn't `localhost:<port>` or
  `127.0.0.1:<port>` (DNS-rebinding protection).
- **Cross-site protection:** every API call needs a per-launch random token. The server sets
  it as a `SameSite=Strict` cookie when it serves the UI; the page reads it and echoes it in an
  `X-Rentbook-Token` header. That header can't be sent cross-origin without a CORS preflight,
  which the server never grants. State-changing calls also need a same-origin `Origin`. A
  random website the owner visits can't read or drive the API.
- **No network at runtime besides the Claude API** (only on an explicit AI click):
  `Content-Security-Policy: default-src 'self'`, no CDNs, no external fonts (system font
  stack), no analytics, Next.js telemetry off (`NEXT_TELEMETRY_DISABLED=1` in the Makefile and
  CI).
- UI tests, screenshots, demos and anything committed use **fixture data only**. Real data only
  ever appears in the owner's own browser.

### 17.4 Screens

1. **Overview** (per quarter, quarter picker): what `status` shows. Counts per property,
   needs review by reason, owner decisions, approximate amounts, AI-categorized, last
   transaction per account (possible missing export), open/closed.
2. **Import:** drag & drop CSV files. Each file is copied into `private/imports/<YYYY-MM-DD>/`,
   then imported exactly as `rentbook import` (account detection, dedupe, categorize, deny-list
   refresh). Per-file results are shown (read / new / already present, warnings, errors with
   file:line). A file whose account can't be detected asks which account it is.
3. **Review:** **one card at a time**, the default filter is "needs review", and a toggle shows
   every row in the quarter. A **Cards / Table** switch (owner request 2026-11-23) shows the
   same filter as one sortable, searchable table; category and property save on change, a
   description opens that row as a card. The table also has an editable **Month** column (the
   booking period; owner request 2026-11-25): six months before the posting month to two after,
   highlighted when it differs from the posting month; the bank date never changes. The browser remembers the last Cards / Table choice
   (owner request 2026-11-25); a link's `?v=` still wins, and opening one row from the table
   doesn't change it. A top-nav **Transactions** link opens Review on every row of the quarter
   being viewed ("All transactions"), which always opens as a table. A **property** dropdown (all properties or one) filters any Review list and is kept when
   switching filter or quarter. Screens show property **names** from config, not codes
   (owner decision 2026-11-25), including Reconcile's "owes" sentences and entry notes;
   Export & close shows "Name (CODE)" because its blocks paste into the CODE-named sheet
   tabs. Codes stay in the CLI, CSV outputs, rules, config and URLs. **Bulk edit** (owner decision 2026-11-23): tick rows
   (or all shown) and set **category + property** for all of them in one request
   (`POST /decisions/bulk`, all or nothing); each row keeps its own month and note, flags
   resolve as for a single decision, and a row in a closed quarter refuses the request. Each card shows the account, date, amount, description,
   category/property/month with their source, review reasons and detail. Actions: accept,
   category, property (buttons per property), month, note, skip, with keyboard shortcuts
   (`a`, `c`, `p`, `m`, `n`, `s`, `←/→`). Saves after every card, exactly like CLI review
   (explicit decisions). **Rule proposals inline after Accept** when the owner corrected
   something: the proposed rule, the impact preview, and [Add rule] [Edit pattern] [This row
   only]. Added rules apply to the rest of the queue immediately.
   **AI:** an "Ask Claude about N rows" button, shown only when `ai.enabled`. It first shows the
   exact redacted payloads and blocked count (dry run) and sends only on confirm. Suggestions
   appear pre-filled on the cards.
   **Ask Claude (per card, owner decision 2026-11-22):** a small chat under the card. Claude
   explains the categorization and can suggest a category and property; **"Apply to card"**
   fills the fields, and the owner still presses Accept. Each question is **one
   self-contained request**: the redacted transaction (as §5.4), the current suggestion, who
   or what made it (no rule names, which can contain tenant names), the review reasons,
   property codes only, the earlier Q&A as text, and the new question. No assistant turns are
   replayed. The owner's question and the earlier turns pass the same deny-list guard: a hit
   refuses the request (reporting file:line only), and a missing deny-list refuses it too.
   "Preview what's sent" shows the exact text and always works; sending requires `ai.enabled`.
   Claude Opus 5.5 at medium effort with a strict JSON answer (`reply`, `category`, `property`,
   `confidence`). Suggestions outside the allowed lists are dropped.
   **Copy for Claude (owner decision 2026-11-22, the default, no per-use cost):** copies the
   same instructions, redacted details and question to the clipboard, for pasting into the
   Claude app or claude.ai (covered by the owner's subscription; the API is billed separately).
   Nothing is sent by rentbook itself, and deny-listed text is never offered for copying. The
   owner may paste Claude's answer back: it joins the conversation (so the next copy includes it),
   and a final "Suggested: <category> · <property>" line, which the instructions ask for, offers
   "Apply to card". "Send via API" appears only when `ai.enabled`.
   **Context (owner decision 2026-11-22):** every card question also carries the **5 most
   similar categorized transactions** from the books (redacted, with category, property, month
   and who decided; the owner's decisions rank first) and the owner's **house notes**
   (`private/bookkeeping-notes.md`, gitignored). **"Context for Claude Project"** (Review screen;
   `rentbook context` in the CLI) produces `rentbook-context.md` to upload as knowledge in a
   Claude Project. It holds the conventions (public, from this spec), property profiles by code,
   the house notes, and **every transaction in the books, redacted** (month, direction, amount
   range, account type, masked description, category, property, decided by).
   **Masking vs. refusing:** deny-listed terms in **bank-derived** text are replaced by
   `<PRIVATE>` (card questions, similar rows, the pack, batch suggestions). Deny-listed terms in
   **text the owner types** (question, conversation, notes) refuse the request, so the owner
   notices. Every output is checked once more as a whole and refused on any remaining hit,
   reporting file:line only. Redaction also masks Chase bill-pay payees that are people
   (`ONLINE PAYMENT … TO <PERSON>`) and the whole `IND ID:` field up to `IND NAME:`.
4. **Reconcile** (view only, plus two item actions; owner decisions 2026-11-23; settling
   stays automatic when the repaying transfer is imported and categorized; there is no manual
   "record settlement"). Each check item has **Open in Review** (opens that row as a card:
   `/review/?q=&f=all&k=<key>`) and **Mark as explained** with a required short note (≤ 300
   characters) for items that are correct but whose other side is outside the imported
   accounts. Explained items stay listed (greyed, with the note and date, **Undo**), don't
   count as things to check (screen, export screen, `rentbook close` warning), are shown in
   `rentbook reconcile`, and are recorded in the session summary. Stored in `explanations`
   (key, note, explained_at); trimming rows removes them. Stale card shares can't be explained:
   a payment resolves them. matched and unmatched card payments,
   non-designated payers, who owes whom per property pair (opening, entries, closing), unpaid
   card shares (stale flagged), unpaired transfers. Same data as `rentbook reconcile`, from one
   shared `reconcile.Report`. Each section says whether it is a **running balance** (who owes
   whom, unpaid card shares: everything since books start) or **this quarter only** (the check
   lists). Each pair shows **carried from earlier** (broken down by the quarter the entries are
   dated in), **new this quarter**, and the balance; a card share shows the dates of the
   charges it covered as well as the payment date. Each entry has **Show rows** (2026-11-26):
   Transactions lists exactly the rows behind it (the payment and the charges it covered, or
   both sides of a transfer), whatever quarter they're booked in, since a card share's charges
   can be a quarter earlier than its payment. A transfer entry also has **Not a debt** (note
   required, **Undo**; §6.2): struck through, it no longer counts toward the balance, and
   `rentbook reconcile` marks it and leaves it out of `due-to-from.csv`. While a quarter is still running, unpaid
   card shares are aged as of **today** (not the quarter's end). For a finished quarter, unpaid
   card shares lists only those still unpaid today; the ones paid since are a count ("N card
   shares were unpaid at quarter end and have been paid since"; owner decision 2026-11-26), so
   a paid stale share no longer counts as a thing to check.
5. **Export & close:** per property, **"Copy <code> rows"** puts the **row block only** on the
   clipboard (owner decision 2026-11-23): tab-separated, columns B..H in the sheet's formats, no
   header, no totals, to paste at cell **B5** of the `<code>Q<n>` tab. Copying is off while any
   row of the quarter needs review. P&L totals per property are shown on screen to check against
   the sheet (not copied). Late items are listed with the tab they belong to. CSV files (ledger,
   totals, late items, due-to/from) stay in the CLI (`rentbook export`, `rentbook reconcile`);
   the annual summary is the Year screen.
   **Close quarter** (inline confirmation; refused while rows need review) **locks** the
   quarter (owner decision 2026-11-23): a row whose period is in a closed quarter can't be
   decided or changed (the API answers 409), and categorization keeps its stored result (new
   rules and payment matching don't change it). A row posted *after* the closed quarter but
   moved into it is a late item and stays editable. **Reopen quarter** removes the lock, is
   recorded (`quarter_reopens`: quarter, reopened_at; the screen shows the last reopen), and
   re-runs categorization so pending changes apply. Review shows a closed quarter read-only.

6. **Reviewing with partners (Zoom screen share).** The owner drives `rentbook serve` and
   shares the screen; partners watch or use Zoom remote control. They don't get their own
   access in 4a (the server is local-only by design).
   - **"Discuss on call" flag:** while preparing, any card can be flagged with a short
     question. A review filter shows only flagged cards, and the Overview counts them. A flag
     doesn't resolve review; deciding a flagged card clears its flag (the question is kept with
     the decision's note). Flags are stored in the DB (`flags` table: key, question,
     created_at).
   - **Session summary** (owner decision 2026-11-23: on screen + **Copy as text**): everything
     since this `rentbook serve` started: decisions (row, before → after, note, and the flag
     question it resolved; a row decided twice is one entry), rules added, imports and
     closes/reopens, flags **still open**, and P&L **totals that changed** (quarter × property ×
     category, before / now / change, against a snapshot taken at start). Kept in memory only:
     it contains real data, so the owner decides where the copied text goes; it's never
     written to disk or into the repo, and a restart starts a new session.

Laptop/desktop layouts only.

### 17.5 API (JSON, all under `/api`, same-origin)

`GET /status?quarter=` · `POST /import` (multipart) · `GET /review?quarter=&all=` ·
`POST /decisions` · `POST /decisions/bulk` · `POST /rules/propose` · `POST /rules` · `GET /reconcile?quarter=` ·
`POST /reconcile/explain` · `DELETE /reconcile/explain/{key}` · `GET /export?quarter=` (per property: row count, TSV row block, totals; late items) ·
`POST /quarters/{q}/close` · `POST /quarters/{q}/reopen` · `GET /annual?year=` ·
`POST /ai/preview` · `POST /ai/send` · `POST /ai/ask/preview` · `POST /ai/ask` ·
`POST /flags` · `DELETE /flags/{key}` ·
`GET /summary` (since server start). Errors return JSON `{error}` with file:line when the
input caused them.

### 17.6 Dependencies (Phase 4a)

Go: none new (stdlib `net/http`, `embed`). UI build only: Next.js, React, TypeScript,
Tailwind CSS, shadcn/ui components (copied into `web/`, not a runtime package), and their
direct peer dependencies. Versions are pinned in `web/package-lock.json`. Anything else needs
owner approval.

### 17.7 Testing

- Go API tests (`httptest`) over the fixture pipeline for every endpoint. These include the
  security checks: a foreign `Host`, a missing or wrong token, a cross-origin `Origin`, and
  binding to a non-loopback address.
- The UI is type-checked, linted and built in CI. Browser end-to-end tests are deferred to 4b.
- `eval`, `make check` and the hooks are unchanged and must stay green.

### 17.8 Exit criteria

- The owner imports, reviews, reconciles and exports **October 2026** entirely in the UI, and
  pastes the copied rows into the sheet.
- CI builds the UI, embeds it, and runs the API tests including the security checks.
- `rentbook serve` is reachable only from the owner's machine (tested).

