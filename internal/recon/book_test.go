package recon

import (
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

type site struct {
	t *testing.T
	b *Book
}

func newSite(t *testing.T) *site { return &site{t: t, b: New()} }

func (s *site) element(floor, name string) string {
	s.t.Helper()
	e, err := s.b.PutElement(Element{Name: name, Floor: floor})
	if err != nil {
		s.t.Fatal(err)
	}
	return e.ID
}

func (s *site) add(e Entry) Entry {
	s.t.Helper()
	if e.Date == "" && e.Kind != KindTheory && e.Kind != KindVoid && e.Kind != KindAllowance {
		e.Date = "2026-12-01"
	}
	if e.Kind == KindReceipt && e.Ref == "" {
		e.Ref = "CH-1"
	}
	if e.Kind == KindTheory && e.Basis == "" {
		e.Basis = "BBS rev A"
	}
	out, err := s.b.Append(e, now)
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *site) allow(c Class, w, o, u int64) {
	s.t.Helper()
	s.add(Entry{Kind: KindAllowance, Class: c, Allowance: &Allowance{WastageBP: w, OverBP: o, UnderBP: u, Source: "test"}})
}

func (s *site) line(id string, m Material) Line {
	s.t.Helper()
	for _, l := range Build(s.b).Lines {
		if l.ElementID == id && l.Material == m {
			return l
		}
	}
	s.t.Fatalf("no line for %s %s", id, m)
	return Line{}
}

func TestKeyFoldsCaseSpacesPunctuationAndLeadingZeros(t *testing.T) {
	same := [][2]string{{"Slab S-01", "slab s1"}, {"Room 1", "Room1"}, {"SLAB  S 1", "slab-s.1"}, {"C0", "c-0"}}
	for _, p := range same {
		if Key(p[0]) != Key(p[1]) {
			t.Errorf("%q and %q should fold together (%q, %q)", p[0], p[1], Key(p[0]), Key(p[1]))
		}
	}
	differ := [][2]string{{"S10", "S1"}, {"S1", "S2"}, {"B1", "C1"}, {"S101", "S11"}}
	for _, p := range differ {
		if Key(p[0]) == Key(p[1]) {
			t.Errorf("%q and %q should stay apart", p[0], p[1])
		}
	}
}

// Trap 20: one element typed two ways is refused, not split into two.
func TestSameElementTypedTwoWaysIsRefused(t *testing.T) {
	s := newSite(t)
	s.element("1st floor", "Slab S1")
	if _, err := s.b.PutElement(Element{Name: "slab s-01", Floor: "1st Floor"}); err == nil {
		t.Fatal("a second Slab S1 on the same floor was accepted")
	}
	if _, err := s.b.PutElement(Element{Name: "Slab S1", Floor: "2nd floor"}); err != nil {
		t.Fatalf("the same slab name on another floor was refused: %v", err)
	}
}

func TestLookAlikesAreNamed(t *testing.T) {
	s := newSite(t)
	s.element("GF", "Column C1")
	s.element("GF", "Colum C1")
	s.element("GF", "Slab S1")
	s.element("GF", "Slab S2")
	got := s.b.LookAlikes()
	if len(got) != 1 || !strings.Contains(got[0], "Colum C1") {
		t.Fatalf("look-alikes = %v", got)
	}
}

func TestFutureDateRefusedAndTodayTakenAtEntry(t *testing.T) {
	s := newSite(t)
	_, err := s.b.Append(Entry{Kind: KindReceipt, Material: "cement", Qty: 1000, Ref: "CH", Date: "2026-12-30"}, now)
	if err == nil {
		t.Fatal("a challan dated tomorrow was accepted")
	}
	if _, err := s.b.Append(Entry{Kind: KindReceipt, Material: "cement", Qty: 1000, Ref: "CH", Date: "2026-12-30"}, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("the same date was refused the next day: %v", err)
	}
}

func TestReceiptNeedsChallanNumber(t *testing.T) {
	s := newSite(t)
	if _, err := s.b.Append(Entry{Kind: KindReceipt, Material: "cement", Qty: 1000, Date: "2026-12-01"}, now); err == nil {
		t.Fatal("a receipt with no challan number was accepted")
	}
}

// Trap 4: no edit, no delete. A correction is a new entry, the original stays.
func TestCorrectionSupersedesAndOriginalStays(t *testing.T) {
	s := newSite(t)
	id := s.element("GF", "Footing F1")
	s.allow(Concrete, 0, 300, 300)
	s.add(Entry{Kind: KindTheory, Element: id, Material: "concrete", Qty: 4_000})
	first := s.add(Entry{Kind: KindIssue, Element: id, Material: "concrete", Qty: 6_000})
	if _, err := s.b.Append(Entry{Kind: KindIssue, Element: id, Material: "concrete", Qty: 4_100, Date: "2026-12-01", Supersedes: first.Seq}, now); err == nil {
		t.Fatal("a correction with no reason was accepted")
	}
	fix := s.add(Entry{Kind: KindIssue, Element: id, Material: "concrete", Qty: 4_100, Supersedes: first.Seq, Reason: "typed 6 for 4.1"})
	if l := s.line(id, "concrete"); l.Issued != 4_100 || l.Status != SoFar {
		t.Fatalf("after correction: %+v", l)
	}
	if len(s.b.Entries) != 4 || s.b.Entries[first.Seq-1].Qty != 6_000 {
		t.Fatal("the original entry was changed or removed")
	}
	if _, err := s.b.Append(Entry{Kind: KindIssue, Element: id, Material: "concrete", Qty: 1, Date: "2026-12-01", Supersedes: first.Seq, Reason: "again"}, now); err == nil {
		t.Fatal("an already-corrected entry was corrected a second time")
	}
	if _, err := s.b.Append(Entry{Kind: KindReturn, Element: id, Material: "concrete", Qty: 1, Date: "2026-12-01", Supersedes: fix.Seq, Reason: "x"}, now); err == nil {
		t.Fatal("an issue was corrected into a return")
	}
	if got := s.b.SupersededBy()[first.Seq]; got != fix.Seq {
		t.Fatalf("superseded by %d", got)
	}
}

func TestVoidCancels(t *testing.T) {
	s := newSite(t)
	id := s.element("GF", "Beam B1")
	s.allow(Steel, 300, 200, 200)
	s.add(Entry{Kind: KindTheory, Element: id, Material: SteelKey(12), Qty: 100_000})
	wrong := s.add(Entry{Kind: KindIssue, Element: id, Material: SteelKey(12), Qty: 50_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: SteelKey(12), Qty: 20_000})
	if _, err := s.b.Append(Entry{Kind: KindVoid, Supersedes: wrong.Seq}, now); err == nil {
		t.Fatal("a void with no reason was accepted")
	}
	s.add(Entry{Kind: KindVoid, Supersedes: wrong.Seq, Reason: "entered twice"})
	if l := s.line(id, SteelKey(12)); l.Issued != 20_000 {
		t.Fatalf("issued %s after void", l.Issued)
	}
}

// Trap 16: a correction recorded late gives the same totals as one in order.
func TestCorrectionOrderDoesNotChangeTotals(t *testing.T) {
	build := func(late bool) Report {
		s := newSite(t)
		id := s.element("1F", "Slab S1")
		s.allow(Cement, 0, 300, 300)
		s.add(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 800_000})
		first := s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 500_000})
		if !late {
			s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 400_000, Supersedes: first.Seq, Reason: "slip said 400"})
		}
		s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 300_000})
		s.add(Entry{Kind: KindReturn, Element: id, Material: "cement", Qty: 50_000})
		s.add(Entry{Kind: KindReceipt, Material: "cement", Qty: 1_000_000})
		if late {
			s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 400_000, Supersedes: first.Seq, Reason: "slip said 400"})
		}
		return Build(s.b)
	}
	a, b := build(false), build(true)
	if a.Lines[0].Issued != 650_000 || a.Lines[0].Issued != b.Lines[0].Issued || a.Materials[0].Store != b.Materials[0].Store || a.Materials[0].Store != 350_000 {
		t.Fatalf("in order %+v / late %+v", a.Materials[0], b.Materials[0])
	}
}

// Trap 15/24: a revised baseline needs a reason, replaces the old one rather
// than adding to it, and the old one stays in the book.
func TestTheoryRevision(t *testing.T) {
	s := newSite(t)
	id := s.element("1F", "Slab S1")
	old := s.add(Entry{Kind: KindTheory, Element: id, Material: SteelKey(10), Qty: 500_000})
	if _, err := s.b.Append(Entry{Kind: KindTheory, Element: id, Material: SteelKey(10), Qty: 900_000, Basis: "BBS rev B"}, now); err == nil {
		t.Fatal("a second baseline replaced the first with no reason")
	}
	rev := s.add(Entry{Kind: KindTheory, Element: id, Material: SteelKey(10), Qty: 520_000, Basis: "BBS rev B", Reason: "extra bars at opening"})
	if rev.Supersedes != old.Seq {
		t.Fatalf("revision supersedes %d", rev.Supersedes)
	}
	if cur, _ := s.b.CurrentTheory(id, SteelKey(10)); cur.Qty != 520_000 {
		t.Fatalf("current %s", cur.Qty)
	}
	if _, err := s.b.Append(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 1}, now); err == nil {
		t.Fatal("a baseline with no basis was accepted")
	}
}

// Trap 3: with no allowance there is no verdict, and a change of allowance is
// recorded with what it replaced.
func TestAllowanceMustBeSetAndChangesAreKept(t *testing.T) {
	s := newSite(t)
	id := s.element("1F", "Slab S1")
	s.add(Entry{Kind: KindTheory, Element: id, Material: "cement", Qty: 800_000})
	s.add(Entry{Kind: KindIssue, Element: id, Material: "cement", Qty: 2_000_000})
	if l := s.line(id, "cement"); l.Status != NoAllowance {
		t.Fatalf("status %s with no allowance set", l.Status)
	}
	if _, err := s.b.Append(Entry{Kind: KindAllowance, Class: Cement, Allowance: &Allowance{OverBP: 300}}, now); err == nil {
		t.Fatal("an allowance with no source was accepted")
	}
	s.allow(Cement, 0, 300, 300)
	s.allow(Cement, 0, 20000/2, 300)
	rep := Build(s.b)
	if a := rep.Allowances[0]; !a.Set || a.Allowance.OverBP != 10000 || a.Previous == nil || a.Previous.OverBP != 300 {
		t.Fatalf("allowance in force %+v", a)
	}
}

func TestDeriveCementAndStaleness(t *testing.T) {
	s := newSite(t)
	id := s.element("1F", "Slab S1")
	conc := s.add(Entry{Kind: KindTheory, Element: id, Material: "concrete", Qty: 2_500})
	e, err := s.b.DeriveCement(id, 320_000, "M20 site-mixed", "")
	if err != nil {
		t.Fatal(err)
	}
	if e.Qty != 800_000 || e.FromConcrete != conc.Seq { // 2.5 m3 x 320 kg/m3 = 800 kg
		t.Fatalf("derived %s from #%d", e.Qty, e.FromConcrete)
	}
	s.add(e)
	if l := s.line(id, "cement"); l.Stale != "" {
		t.Fatalf("fresh derivation marked stale: %s", l.Stale)
	}
	s.add(Entry{Kind: KindTheory, Element: id, Material: "concrete", Qty: 3_000, Basis: "BOQ rev 2", Reason: "deeper slab"})
	if l := s.line(id, "cement"); l.Stale == "" {
		t.Fatal("cement worked out from a replaced concrete baseline was not marked stale")
	}
	if _, err := s.b.DeriveCement(s.element("1F", "Beam B9"), 320_000, "M20", ""); err == nil {
		t.Fatal("cement derived with no concrete baseline")
	}
}
