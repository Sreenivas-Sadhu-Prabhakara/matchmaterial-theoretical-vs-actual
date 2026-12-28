package recon

import (
	"strings"
	"testing"
)

func TestElementVerdicts(t *testing.T) {
	s := newSite(t)
	s.allow(Steel, 300, 200, 200)
	over := s.element("1F", "Slab S1")
	open := s.element("1F", "Slab S2")
	short := s.element("1F", "Beam B1")
	empty := s.element("1F", "Beam B2")
	done0 := s.element("1F", "Beam B3")
	m := SteelKey(12)
	for _, id := range []string{over, open, short, empty, done0} {
		s.add(Entry{Kind: KindTheory, Element: id, Material: m, Qty: 1_000_000})
	}
	s.add(Entry{Kind: KindIssue, Element: over, Material: m, Qty: 1_100_000})
	s.add(Entry{Kind: KindIssue, Element: open, Material: m, Qty: 400_000})
	s.add(Entry{Kind: KindIssue, Element: short, Material: m, Qty: 900_000})
	for _, id := range []string{short, done0} {
		el, _ := s.b.Element(id)
		el.Complete = true
		if _, err := s.b.PutElement(el); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]Status{over: Over, open: SoFar, short: Under, empty: NothingIssued, done0: Under}
	for id, st := range want {
		if l := s.line(id, m); l.Status != st {
			t.Errorf("%s: %s, want %s (%s)", id, l.Status, st, l.Why)
		}
	}
	if l := s.line(over, m); l.Variance != 100_000 || l.Upper != 1_050_600 {
		t.Errorf("variance %s upper %s", l.Variance, l.Upper)
	}
}

// Trap 11: material issued against nothing is flagged, never silently left out.
func TestIssuedWithoutBaselineAndNegative(t *testing.T) {
	s := newSite(t)
	s.allow(Cement, 0, 300, 300)
	id := s.element("GF", "Plinth beam PB1")
	s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 150_000})
	if l := s.line(id, "cement"); l.Status != NoBaseline || !l.Status.Flagged() {
		t.Fatalf("status %s", l.Status)
	}
	id2 := s.element("GF", "Plinth beam PB2")
	s.add(Entry{Kind: KindTheory, Element: id2, Material: "cement", Qty: 100_000})
	s.add(Entry{Kind: KindIssue, Element: id2, Material: "cement", Qty: 50_000})
	s.add(Entry{Kind: KindReturn, Element: id2, Material: "cement", Qty: 60_000})
	if l := s.line(id2, "cement"); l.Status != Negative {
		t.Fatalf("status %s", l.Status)
	}
}

// Unallocated issues and a store that went below zero must show at the
// material level, where an element-only view would read clean.
func TestMaterialTotalsCountUnallocatedAndStore(t *testing.T) {
	s := newSite(t)
	s.allow(Cement, 0, 300, 300)
	id := s.element("GF", "Slab S1")
	s.add(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 1_000_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 1_000_000})
	s.add(Entry{Kind: KindIssue, Material: "cement", Qty: 200_000}) // "general site use"
	s.add(Entry{Kind: KindReceipt, Material: "cement", Qty: 1_100_000})
	rep := Build(s.b)
	if l := rep.Lines[0]; l.Status != SoFar {
		t.Fatalf("element status %s", l.Status)
	}
	m := rep.Materials[0]
	if m.Issued != 1_200_000 || m.Unallocated != 200_000 || m.Status != Over || m.Store != -100_000 {
		t.Fatalf("material line %+v", m)
	}
	notes := strings.Join(m.Notes, " ")
	if !strings.Contains(notes, "issued to no element") || !strings.Contains(notes, "More issued than received") {
		t.Fatalf("notes %q", notes)
	}
}

// A floor total inside its limit must not hide an element that is over.
func TestFloorTotalNamesHiddenFlags(t *testing.T) {
	s := newSite(t)
	s.allow(Concrete, 0, 500, 500)
	a := s.element("2F", "Slab S1")
	b := s.element("2F", "Slab S2")
	s.add(Entry{Kind: KindTheory, Element: a, Material: "concrete", Qty: 10_000})
	s.add(Entry{Kind: KindTheory, Element: b, Material: "concrete", Qty: 10_000})
	s.add(Entry{Kind: KindIssue, Element: a, Material: "concrete", Qty: 12_000})
	s.add(Entry{Kind: KindIssue, Element: b, Material: "concrete", Qty: 8_500})
	rep := Build(s.b)
	if len(rep.Floors) != 1 {
		t.Fatalf("floors %+v", rep.Floors)
	}
	f := rep.Floors[0]
	if f.Status != SoFar || f.Flagged != 1 || !strings.Contains(f.Why, "hides 1 flagged") {
		t.Fatalf("floor %+v", f)
	}
}

// CPWD compares steel diameter by diameter: 12 mm over is not cancelled by
// 16 mm under, and the all-diameter subtotal says it is only a subtotal.
func TestSteelDiametersAreJudgedSeparately(t *testing.T) {
	s := newSite(t)
	s.allow(Steel, 0, 200, 200)
	id := s.element("1F", "Slab S1")
	s.add(Entry{Kind: KindTheory, Element: id, Material: SteelKey(12), Qty: 1_000_000})
	s.add(Entry{Kind: KindTheory, Element: id, Material: SteelKey(16), Qty: 1_000_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: SteelKey(12), Qty: 1_150_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: SteelKey(16), Qty: 850_000})
	rep := Build(s.b)
	if s.line(id, SteelKey(12)).Status != Over {
		t.Fatal("12 mm excess not flagged")
	}
	st := rep.SteelTotal
	if st == nil || st.Issued != 2_000_000 || st.Status.Flagged() || !strings.Contains(strings.Join(st.Notes, " "), "hides 1 flagged") {
		t.Fatalf("steel total %+v", st)
	}
}

func TestEmptyBookReportsNothingAsClean(t *testing.T) {
	rep := Build(New())
	if len(rep.Lines) != 0 || len(rep.Materials) != 0 || rep.Counts[Within] != 0 {
		t.Fatalf("%+v", rep)
	}
	for _, a := range rep.Allowances {
		if a.Set {
			t.Fatal("an allowance is set on an empty book")
		}
	}
}

// More returned from general use than was ever issued to it is impossible: it
// must flag the site total, not pull an over-issued site back to "within".
func TestUnallocatedReturnsBeyondIssuesAreFlagged(t *testing.T) {
	s := newSite(t)
	s.allow(Cement, 0, 300, 300)
	id := s.element("GF", "Slab S1")
	s.add(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 1_000_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 1_100_000}) // over at the element
	s.add(Entry{Kind: KindIssue, Material: "cement", Qty: 50_000})
	s.add(Entry{Kind: KindReturn, Material: "cement", Qty: 150_000}) // 100 kg more back than went out
	el, _ := s.b.Element(id)
	el.Complete = true
	if _, err := s.b.PutElement(el); err != nil {
		t.Fatal(err)
	}
	m := Build(s.b).Materials[0]
	if m.Issued != 1_000_000 || m.Status != Negative || !m.Status.Flagged() || !strings.Contains(m.Why, "100.000 kg") {
		t.Fatalf("site total reads %s: %s", m.Status, m.Why)
	}
	if notes := strings.Join(m.Notes, " "); strings.Contains(notes, "-100.000 kg was issued") {
		t.Errorf("notes %q", notes)
	}
}
