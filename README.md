# MatchMaterial: theoretical vs actual consumption reconciler

MatchMaterial is part of **Open MSME**, a set of free, open-source tools for micro and small businesses in India and the Philippines (<https://sreenivas-sadhu-prabhakara.github.io/openmsme/>).

It is a single Go binary. It compares the cement, concrete and steel each structural element *needed*, taken from the bar bending schedule, the BOQ and the mix design, with what the site store actually *issued* to it, taken from issue slips and challans. It flags every element, floor and material whose consumption is outside the allowance you set. It runs on your own machine, serves a small web interface from the binary, and keeps everything in one local JSON file.

## What it does

- **Baselines per element.** You record a theoretical quantity for each element (slab, beam, column, footing) on each floor, for each material: cement (kg), concrete (m³), and steel by bar diameter (kg). Each baseline carries a note of where it came from. You can type baselines in, import them from a CSV file (checked first, then imported), or work the cement out from the element's concrete baseline × the mix design's cement content in kg/m³.
- **Actuals from challans.** You record supplier challans as receipts, store issues to an element (or to no element, as "unallocated"), and returns from an element.
- **The comparison.** For each element and material: upper limit = theoretical × (1 + wastage) × (1 + over); lower limit = theoretical × (1 + wastage) × (1 − under). Issued (issues less returns) above the upper limit is **over**, judged at once. Below the lower limit on an element you have marked **finished** is **less than expected**. The same check runs on floor totals and on site totals per material. The site totals include unallocated issues and receipts, and the store balance (received less issued) is shown.
- **Variance report** on screen, as CSV, and printable. The full site book also exports as CSV.

### The ways this tool could mislead you, and what it does about each

| Risk | What the tool does | Tests |
| --- | --- | --- |
| **Wrong units or scale:** tonnes typed as kg, a 40 kg bag counted as 50 kg, a float rounding error at the limit | Every material has one fixed unit, and every entry is converted to it as it is saved. The text you typed is kept. Bags need a bag mass you set yourself, and none is assumed. Quantities are integers in thousandths of the unit. Limits are rounded inward to the gram or litre, which keeps the comparison exact, and one gram over is over. | `qty_test.go`: `TestAllowanceLimitsAreExactAtTheBoundary`, `TestOneGramOverIsOver`, `TestToCanonicalUnits` |
| **A typed number misread:** `1,5` becoming 15 | A comma is accepted only as a well-formed Indian (1,00,000) or international (100,000) thousands separator. Anything else is refused, and the message quotes what was typed. | `TestParseQtyRefusesMisplacedCommasAndJunk`, `TestAPIRefusals` |
| **Material that vanishes from the check:** issued to "general use", issued to an element with no baseline, one element typed two ways | Unallocated issues count in the site total for the material, with a note. An issue with no baseline is flagged. Names are matched with case, spaces, punctuation and leading zeros ignored, so a duplicate element is refused. Near-identical names are listed beside the report. A floor or site total that is inside its limit says how many flagged element rows it hides. | `TestIssuedWithoutBaselineAndNegative`, `TestMaterialTotalsCountUnallocatedAndStore`, `TestSameElementTypedTwoWaysIsRefused`, `TestLookAlikesAreNamed`, `TestFloorTotalNamesHiddenFlags`, `TestSteelDiametersAreJudgedSeparately` |
| **An allowance assumed, or quietly loosened** | No allowance is built in. With none set, a row gets "no verdict" instead of a guess. Every allowance is an entry in the append-only book, with its source, and the report shows the one in force beside what it replaced. | `TestAllowanceMustBeSetAndChangesAreKept` |
| **A baseline doubled or silently changed:** the BBS imported twice, a drawing revision, a cement figure left behind when the concrete changed | Each element and material has one baseline in force. A new figure replaces it only with a reason, and the old one stays in the book. A second import of the same file changes nothing. A cement baseline worked out from a concrete baseline that was later revised is marked stale. | `TestImportCreatesSumsAndIsIdempotent`, `TestImportRevisionNamesOldAndNew`, `TestTheoryRevision`, `TestDeriveCementAndStaleness` |
| **History rewritten:** an issue edited down after the fact, a correction recorded late that changes totals, a damaged file opened as empty | No edit or delete path exists. A correction or cancellation is a new entry naming the one it replaces. Totals are replayed from the entries still in force, so they do not depend on the order corrections were made. A file that is empty, cut off, out of sequence or names a missing element is refused at start-up. | `TestCorrectionSupersedesAndOriginalStays`, `TestVoidCancels`, `TestCorrectionOrderDoesNotChangeTotals`, `TestDamagedDataFilesAreRefused`, `TestFailedWriteChangesNothing` |

## Who it's for

Builders, project-management consultants and project owners in India and the Philippines who buy cement and steel for a site and want to know, element by element, whether what was issued matches what the structure needed. It is meant for the period before over-ordering or pilferage shows up as a blown budget.

## The named rules it implements

No statute sets wastage allowances for a private site. The allowance is the operator's to set, and the tool insists on it. The one published set of figures it offers, as a preset you must load and save yourself, is:

| Rule | Instrument | Where checked |
| --- | --- | --- |
| Theoretical steel = quantity per design incl. authorised laps and chairs **+ 3% cutting wastage**, compared **diameter-wise** | CPWD General Conditions of Contract 2023 (Construction Works), Clause 38(i)(b) | Read in the GCC 2023 text, <https://iitk.ac.in/iwd/file/2026/18-Civil-D2-2026-27/GCC-2023.pdf>, 29 Dec 2026. The OM of 22.09.2023 says the book took effect at once. |
| Permitted variation on theoretical quantities: **cement 3% ±** (works put to tender at not more than Rs 25 lakh), **2% ±** (more than Rs 25 lakh); **steel 2% ±** per diameter; all other materials **nil** | CPWD GCC 2023, Schedule F, Clause 38(ii) | Same document, same date |
| Theoretical cement from Delhi Schedule of Rates constants | CPWD GCC 2023, Clause 38(i)(a) | Same document. **Not implemented:** the DSR constants are not carried, and you enter your own mix design's cement content instead. |

These are contract conditions for works let on CPWD's standard form, not law for every site. The tool says so wherever the preset appears. Concrete is left unset by the preset: Schedule F names cement, bitumen and steel, and whether "all other materials: nil" applies to ready-mixed concrete is your contract's question. No Philippine figure is built in. No DPWH or other Philippine source was looked up, so set your own.

The baseline CSV layout (`element, floor, material, dia_mm, quantity, unit, basis`) is **this tool's own**, not any published BBS or BOQ format. It is read in exactly one place, `internal/recon/csv.go`.

## Install and run

```sh
go build
./matchmaterial-theoretical-vs-actual -addr 127.0.0.1:8080 -data ./matchmaterial-theoretical-vs-actual-data.json
```

Open the address it prints. Go 1.25 or later; standard library only. Tests:

```sh
gofmt -l . && go vet ./... && go test ./...
```

Start with **Allowances & settings**: set the cement bag mass if you will enter bags, then set an allowance for each material. Next, add elements and baselines under **Baselines**. Then enter receipts, issues and returns under **Challans & issues**. Mark an element finished once all its material is in.

## Scope and accuracy (what it does NOT do)

- It knows only what is entered. It cannot see material that left the store without an issue slip. "Store should hold" is what a physical count should find, and the tool does not take or record stock counts.
- Cement, concrete and steel (6 to 40 mm) only. No sand, aggregate, masonry, formwork or admixtures.
- It does not compute bar weights, cutting lengths or mix proportions. Use [RebarCalc](https://sreenivas-sadhu-prabhakara.github.io/rebarcalc-bbs-steel-weight/) and [MixMate](https://sreenivas-sadhu-prabhakara.github.io/mixmate-concrete-mortar-calculator/). Challan-to-PO matching is [GateReco](https://sreenivas-sadhu-prabhakara.github.io/gatereco-delivery-challan-reconciliation/)'s job.
- "Finished" is a flag on the element that you can switch back. That switch is not logged in the book, so it can hide a "less than expected" verdict without trace.
- Look-alike detection catches spacing, case, punctuation, leading zeros and small spelling slips with the same numbers. It does not catch "Second floor" against "2nd floor".
- Append-only applies **inside the tool**. The data file is plain JSON, readable and writable by the user account that runs the tool (mode 0600) and by anyone with access to that account or a backup of the file. It is not tamper-evident, and a hand edit that keeps the file consistent will not be detected.
- Times are recorded in UTC and shown in the browser's local time. The challan date is what you type, and it may not be after today.
- A verdict is a prompt to look, not a finding of theft. Over-consumption can be a design change, a burst form or a rejected batch. A shortfall can be an issue nobody wrote down.

## Licence

MIT. See [LICENSE](LICENSE).
