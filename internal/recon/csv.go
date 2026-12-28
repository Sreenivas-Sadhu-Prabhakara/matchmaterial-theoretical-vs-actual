package recon

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The layout of the baseline import file is this tool's own, documented in
// the README and on the Baselines tab. It is not any published BBS format.
var importColumns = []string{"element", "floor", "material", "dia_mm", "quantity", "unit", "basis"}
var requiredColumns = []string{"element", "floor", "material", "quantity", "unit"}

const maxImportRows = 20000

// ImportLine is one element-and-material baseline the import touches.
type ImportLine struct {
	Element  string   `json:"element"`
	Floor    string   `json:"floor"`
	Material Material `json:"material"`
	Label    string   `json:"label"`
	Unit     string   `json:"unit"`
	Old      Qty      `json:"old"`
	New      Qty      `json:"new"`
	Rows     []int    `json:"rows"` // file rows summed into it
}

// ImportResult says exactly what an import did, or would do.
type ImportResult struct {
	Applied     bool         `json:"applied"`
	Rows        int          `json:"rows"`
	NewElements []string     `json:"newElements"`
	Added       []ImportLine `json:"added"`
	Revised     []ImportLine `json:"revised"`
	Unchanged   []ImportLine `json:"unchanged"`
	Warnings    []string     `json:"warnings"`
	Errors      []string     `json:"errors"`
}

// Clone is a deep copy, used to try an import without keeping it.
func (b *Book) Clone() *Book {
	raw, _ := json.Marshal(b)
	out := New()
	_ = json.Unmarshal(raw, out)
	out.Normalise()
	return out
}

// ImportTheory reads a baseline file into the book. Rows for the same element
// and material within one file are summed (a BBS lists many bar marks of one
// diameter); the sum then replaces the baseline in force, as a revision with
// the import's basis as its reason. Importing the same file twice therefore
// changes nothing the second time, instead of doubling every baseline.
//
// If any row is wrong nothing is imported and every bad row is named.
func (b *Book) ImportTheory(r io.Reader, basis string, now time.Time) (ImportResult, error) {
	res := ImportResult{NewElements: []string{}, Added: []ImportLine{}, Revised: []ImportLine{},
		Unchanged: []ImportLine{}, Warnings: []string{}, Errors: []string{}}
	basis = strings.TrimSpace(basis)
	if basis == "" {
		return res, errors.New("say what this file is, e.g. BBS rev C for drawings S-201 to S-205")
	}
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	records, err := cr.ReadAll()
	if err != nil {
		return res, fmt.Errorf("the file could not be read as CSV: %w", err)
	}
	if len(records) == 0 {
		return res, errors.New("the file is empty")
	}
	col := map[string]int{}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		known := false
		for _, c := range importColumns {
			known = known || c == name
		}
		if !known {
			res.Warnings = append(res.Warnings, fmt.Sprintf("column %q is not used and was ignored", h))
			continue
		}
		if _, dup := col[name]; dup {
			return res, fmt.Errorf("column %q appears twice", name)
		}
		col[name] = i
	}
	missing := []string{}
	for _, c := range requiredColumns {
		if _, ok := col[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return res, fmt.Errorf("the first row must name the columns; missing: %s", strings.Join(missing, ", "))
	}
	if len(records)-1 > maxImportRows {
		return res, fmt.Errorf("the file has more than %d rows", maxImportRows)
	}

	type group struct {
		line  ImportLine
		basis string
	}
	groups := map[string]*group{}
	order := []string{}
	get := func(rec []string, name string) string {
		i, ok := col[name]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	for n, rec := range records[1:] {
		row := n + 2 // the header is row 1
		blank := true
		for _, f := range rec {
			blank = blank && strings.TrimSpace(f) == ""
		}
		if blank {
			continue
		}
		res.Rows++
		name, floor := get(rec, "element"), get(rec, "floor")
		if Key(name) == "" || Key(floor) == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("row %d: element and floor are both needed", row))
			continue
		}
		m, err := importMaterial(get(rec, "material"), get(rec, "dia_mm"))
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("row %d: %v", row, err))
			continue
		}
		q, _, err := ToCanonical(m, get(rec, "quantity"), get(rec, "unit"), b.Project.BagKg)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("row %d: %v", row, err))
			continue
		}
		if q <= 0 {
			res.Errors = append(res.Errors, fmt.Sprintf("row %d: the quantity must be more than nought", row))
			continue
		}
		key := elementKey(floor, name) + "\x00" + string(m)
		g, ok := groups[key]
		if !ok {
			info, _ := m.Info()
			g = &group{line: ImportLine{Element: name, Floor: floor, Material: m, Label: info.Label, Unit: info.Unit}, basis: get(rec, "basis")}
			groups[key] = g
			order = append(order, key)
		}
		g.line.New += q
		g.line.Rows = append(g.line.Rows, row)
	}
	if res.Rows == 0 && len(res.Errors) == 0 {
		return res, errors.New("the file has a header but no rows")
	}
	if len(res.Errors) > 0 {
		return res, fmt.Errorf("%d row(s) are wrong, so nothing was imported", len(res.Errors))
	}

	for _, key := range order {
		g := groups[key]
		el, found := b.FindElement(g.line.Floor, g.line.Element)
		if !found {
			el, err = b.PutElement(Element{Name: g.line.Element, Floor: g.line.Floor})
			if err != nil {
				return res, err
			}
			res.NewElements = append(res.NewElements, fmt.Sprintf("%s (%s)", el.Name, el.Floor))
		} else if el.Name != g.line.Element || el.Floor != g.line.Floor {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%q on %q in the file was matched to %q on %q", g.line.Element, g.line.Floor, el.Name, el.Floor))
		}
		g.line.Element, g.line.Floor = el.Name, el.Floor
		if len(g.line.Rows) > 1 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("rows %s were summed into %s, %s", joinInts(g.line.Rows), el.Name, g.line.Label))
		}
		entryBasis := g.basis
		if entryBasis == "" {
			entryBasis = basis
		}
		in := Entry{Kind: KindTheory, Element: el.ID, Material: g.line.Material, Qty: g.line.New,
			Entered: fmt.Sprintf("import, rows %s", joinInts(g.line.Rows)), Basis: entryBasis}
		if cur, has := b.CurrentTheory(el.ID, g.line.Material); has {
			g.line.Old = cur.Qty
			if cur.Qty == g.line.New {
				res.Unchanged = append(res.Unchanged, g.line)
				continue
			}
			in.Supersedes, in.Reason = cur.Seq, "re-imported: "+basis
			res.Revised = append(res.Revised, g.line)
		} else {
			res.Added = append(res.Added, g.line)
		}
		if _, err := b.Append(in, now); err != nil {
			return res, fmt.Errorf("%s, %s: %w", el.Name, g.line.Label, err)
		}
	}
	res.Applied = true
	return res, nil
}

func importMaterial(raw, dia string) (Material, error) {
	m := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(m, "steel-") {
		if dia != "" {
			return "", errors.New("give the diameter once: in material (steel-12) or in dia_mm, not both")
		}
		m, dia = "steel", strings.TrimPrefix(m, "steel-")
	}
	switch m {
	case "cement", "concrete":
		if dia != "" {
			return "", fmt.Errorf("%s has no bar diameter; leave dia_mm blank", m)
		}
		return Material(m), nil
	case "steel":
		d, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(dia), "mm")))
		if err != nil {
			return "", fmt.Errorf("steel needs a bar diameter in dia_mm, got %q", dia)
		}
		for _, ok := range SteelDiameters {
			if ok == d {
				return SteelKey(d), nil
			}
		}
		return "", fmt.Errorf("%d mm is not a bar size this tool offers", d)
	}
	return "", fmt.Errorf("material %q: use cement, concrete or steel", raw)
}

func joinInts(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// cell defuses a value a spreadsheet would run as a formula. A plain negative
// number written by this tool, such as -12.500, is left alone.
func cell(s string) string {
	if s == "" || !strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return s
	}
	if s[0] == '-' && len(s) > 1 && strings.Trim(s[1:], "0123456789,.") == "" {
		return s
	}
	return "'" + s
}

func cells(v ...string) []string {
	for i := range v {
		v[i] = cell(v[i])
	}
	return v
}

// WriteReportCSV writes the three levels of the report one after the other.
func WriteReportCSV(w io.Writer, rep Report) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"MatchMaterial variance report. Quantities in the unit named on each row. Limits use the allowances listed at the end."})
	_ = cw.Write([]string{"level", "floor", "element", "material", "unit", "theoretical", "issued", "lower_limit", "upper_limit", "variance", "status", "why"})
	for _, l := range rep.Lines {
		theory := ""
		if l.HasTheory {
			theory = l.Theory.String()
		}
		_ = cw.Write(cells("element", l.Floor, l.Element, l.Label, l.Unit, theory, l.Issued.String(), limit(l.Status, l.Lower), limit(l.Status, l.Upper), l.Variance.String(), string(l.Status), l.Why+" "+l.Stale))
	}
	for _, f := range rep.Floors {
		_ = cw.Write(cells("floor", f.Floor, "", f.Label, f.Unit, f.Theory.String(), f.Issued.String(), limit(f.Status, f.Lower), limit(f.Status, f.Upper), f.Variance.String(), string(f.Status), f.Why))
	}
	_ = cw.Write([]string{})
	_ = cw.Write([]string{"material", "unit", "theoretical", "lower_limit", "upper_limit", "issued_to_elements", "issued_unallocated", "issued_total", "received", "store_balance", "variance", "status", "why", "notes"})
	ms := rep.Materials
	if rep.SteelTotal != nil {
		ms = append(append([]MaterialLine{}, ms...), *rep.SteelTotal)
	}
	for _, m := range ms {
		_ = cw.Write(cells(m.Label, m.Unit, m.Theory.String(), limit(m.Status, m.Lower), limit(m.Status, m.Upper), m.ToElements.String(), m.Unallocated.String(), m.Issued.String(), m.Received.String(), m.Store.String(), m.Variance.String(), string(m.Status), m.Why, strings.Join(m.Notes, " ")))
	}
	_ = cw.Write([]string{})
	_ = cw.Write([]string{"class", "wastage_pct", "over_pct", "under_pct", "source"})
	for _, a := range rep.Allowances {
		if !a.Set {
			_ = cw.Write([]string{string(a.Class), "", "", "", "NOT SET: no verdict for this class"})
			continue
		}
		_ = cw.Write(cells(string(a.Class), PercentString(a.Allowance.WastageBP), PercentString(a.Allowance.OverBP), PercentString(a.Allowance.UnderBP), a.Allowance.Source))
	}
	cw.Flush()
	return cw.Error()
}

func limit(s Status, q Qty) string {
	if s == NoAllowance || s == NoBaseline || s == Negative {
		return ""
	}
	return q.String()
}

// WriteBookCSV writes every entry ever made, superseded ones included.
func WriteBookCSV(w io.Writer, b *Book) error {
	gone := b.SupersededBy()
	names := map[string]Element{}
	for _, e := range b.Elements {
		names[e.ID] = e
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"seq", "kind", "recorded_at_utc", "date", "floor", "element", "material", "quantity", "unit", "as_entered", "ref", "party", "basis", "supersedes", "superseded_by", "reason", "allowance"})
	entries := append([]Entry{}, b.Entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Seq < entries[j].Seq })
	for _, e := range entries {
		el := names[e.Element]
		sup, by, unit, qty, allow := "", "", "", "", ""
		if e.Supersedes != 0 {
			sup = strconv.Itoa(e.Supersedes)
		}
		if s, ok := gone[e.Seq]; ok {
			by = strconv.Itoa(s)
		}
		if info, ok := e.Material.Info(); ok {
			unit = info.Unit
			if e.Kind != KindVoid {
				qty = e.Qty.String()
			}
		}
		if e.Allowance != nil {
			allow = fmt.Sprintf("%s: wastage %s%%, over %s%%, under %s%%; %s", e.Class, PercentString(e.Allowance.WastageBP), PercentString(e.Allowance.OverBP), PercentString(e.Allowance.UnderBP), e.Allowance.Source)
		}
		elementName := el.Name
		if e.Element == "" && (e.Kind == KindIssue || e.Kind == KindReturn) {
			elementName = "(unallocated)"
		}
		_ = cw.Write(cells(strconv.Itoa(e.Seq), string(e.Kind), e.RecordedAt.Format(time.RFC3339), e.Date, el.Floor, elementName, e.Material.Label(), qty, unit, e.Entered, e.Ref, e.Party, e.Basis, sup, by, e.Reason, allow))
	}
	cw.Flush()
	return cw.Error()
}
