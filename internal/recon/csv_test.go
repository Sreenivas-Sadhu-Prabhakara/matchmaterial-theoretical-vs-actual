package recon

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
)

const bbs = `element,floor,material,dia_mm,quantity,unit,bar_mark
Slab S1,1st floor,steel,10,"1,250.5",kg,a
Slab S1,1st floor,steel,10,249.5,kg,b
slab s-01,1st Floor,steel,12,0.8,t,c
Slab S1,1st floor,concrete,,12.6,m3,
Beam B1,1st floor,steel-16,,310,kg,
`

func TestImportCreatesSumsAndIsIdempotent(t *testing.T) {
	b := New()
	res, err := b.ImportTheory(strings.NewReader(bbs), "BBS rev A", now)
	if err != nil {
		t.Fatalf("%v %+v", err, res.Errors)
	}
	if len(res.NewElements) != 2 || len(res.Added) != 4 || res.Rows != 5 {
		t.Fatalf("%+v", res)
	}
	el, _ := b.FindElement("1st floor", "Slab S1")
	if cur, _ := b.CurrentTheory(el.ID, SteelKey(10)); cur.Qty != 1_500_000 {
		t.Fatalf("10 mm rows summed to %s, want 1,500.000", cur.Qty)
	}
	if cur, _ := b.CurrentTheory(el.ID, SteelKey(12)); cur.Qty != 800_000 {
		t.Fatalf("0.8 t read as %s kg", cur.Qty)
	}
	if !strings.Contains(strings.Join(res.Warnings, "|"), "bar_mark") {
		t.Fatalf("unused column not mentioned: %v", res.Warnings)
	}
	entries := len(b.Entries)
	again, err := b.ImportTheory(strings.NewReader(bbs), "BBS rev A", now)
	if err != nil || len(again.Unchanged) != 4 || len(again.Added) != 0 || len(b.Entries) != entries {
		t.Fatalf("re-import changed the book: %v %+v", err, again)
	}
	if cur, _ := b.CurrentTheory(el.ID, SteelKey(10)); cur.Qty != 1_500_000 {
		t.Fatalf("re-import doubled the baseline to %s", cur.Qty)
	}
}

func TestImportRevisionNamesOldAndNew(t *testing.T) {
	b := New()
	if _, err := b.ImportTheory(strings.NewReader(bbs), "BBS rev A", now); err != nil {
		t.Fatal(err)
	}
	rev := "element,floor,material,dia_mm,quantity,unit\nBeam B1,1st floor,steel,16,330,kg\n"
	res, err := b.ImportTheory(strings.NewReader(rev), "BBS rev B", now)
	if err != nil || len(res.Revised) != 1 || res.Revised[0].Old != 310_000 || res.Revised[0].New != 330_000 {
		t.Fatalf("%v %+v", err, res)
	}
	el, _ := b.FindElement("1st floor", "Beam B1")
	cur, _ := b.CurrentTheory(el.ID, SteelKey(16))
	if cur.Reason != "re-imported: BBS rev B" || cur.Supersedes == 0 {
		t.Fatalf("revision entry %+v", cur)
	}
}

// One bad row means nothing is imported, and every bad row is named.
func TestImportIsAllOrNothing(t *testing.T) {
	b := New()
	bad := "element,floor,material,dia_mm,quantity,unit\n" +
		"Slab S1,1F,steel,10,100,kg\n" +
		"Slab S1,1F,steel,10,\"1,5\",kg\n" + // decimal comma
		"Slab S1,1F,steel,11,100,kg\n" + // no such bar
		"Slab S1,1F,cement,,10,bag\n" + // bag mass not set
		"Slab S1,1F,concrete,,4,kg\n" + // wrong unit
		",1F,steel,10,1,kg\n"
	res, err := b.ImportTheory(strings.NewReader(bad), "BBS", now)
	if err == nil || len(res.Errors) != 5 || len(b.Entries) != 0 || len(b.Elements) != 0 {
		t.Fatalf("err %v, errors %v, entries %d, elements %d", err, res.Errors, len(b.Entries), len(b.Elements))
	}
	if !strings.Contains(res.Errors[0], "row 3") || !strings.Contains(res.Errors[0], "thousands separator") {
		t.Fatalf("first error %q", res.Errors[0])
	}
}

func TestImportRefusesBadFiles(t *testing.T) {
	for name, file := range map[string]string{
		"empty":       "",
		"header only": "element,floor,material,quantity,unit\n",
		"no unit":     "element,floor,material,quantity\nS1,1F,cement,10\n",
		"twice":       "element,floor,material,quantity,unit,unit\nS1,1F,cement,10,kg,kg\n",
	} {
		if _, err := New().ImportTheory(strings.NewReader(file), "x", now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New().ImportTheory(strings.NewReader(bbs), " ", now); err == nil {
		t.Error("an import with no basis was accepted")
	}
}

func TestExportsDefuseFormulas(t *testing.T) {
	s := newSite(t)
	s.allow(Cement, 0, 300, 300)
	id := s.element("GF", "=HYPERLINK(\"x\")")
	s.add(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 100_000, Basis: "@sum"})
	s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 50_000, Ref: "-1+2"})
	var rep, book bytes.Buffer
	if err := WriteReportCSV(&rep, Build(s.b)); err != nil {
		t.Fatal(err)
	}
	if err := WriteBookCSV(&book, s.b); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{rep.String(), book.String()} {
		rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
		if err != nil {
			// the report has sections of different widths
			r := csv.NewReader(strings.NewReader(out))
			r.FieldsPerRecord = -1
			if rows, err = r.ReadAll(); err != nil {
				t.Fatal(err)
			}
		}
		for _, row := range rows {
			for _, c := range row {
				if c != "" && strings.ContainsRune("=+@", rune(c[0])) || strings.HasPrefix(c, "-1+") {
					t.Errorf("live formula in export: %q", c)
				}
			}
		}
	}
	if !strings.Contains(rep.String(), ",-50.000,") {
		t.Errorf("negative variance was mangled:\n%s", rep.String())
	}
}
