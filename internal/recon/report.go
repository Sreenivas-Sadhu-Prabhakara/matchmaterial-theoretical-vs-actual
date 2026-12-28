package recon

import (
	"fmt"
	"sort"
)

// Status is the verdict on one row of the report.
type Status string

const (
	Over          Status = "over"           // more issued than the upper limit
	Under         Status = "under"          // finished element, less issued than the lower limit
	Within        Status = "within"         // finished element, inside both limits
	SoFar         Status = "so-far"         // not finished, not over the upper limit yet
	NothingIssued Status = "nothing-issued" // a baseline, but no issue recorded against it
	NoBaseline    Status = "no-baseline"    // material issued with no design quantity to judge it by
	NoAllowance   Status = "no-allowance"   // no allowance set for the class: no verdict
	Negative      Status = "negative"       // more returned than issued
)

// Flagged reports whether a status needs someone to look at it.
func (s Status) Flagged() bool { return s == Over || s == Under || s == NoBaseline || s == Negative }

// Line is one element and one material.
type Line struct {
	ElementID string   `json:"elementId"`
	Element   string   `json:"element"`
	Floor     string   `json:"floor"`
	Complete  bool     `json:"complete"`
	Material  Material `json:"material"`
	Label     string   `json:"label"`
	Unit      string   `json:"unit"`
	HasTheory bool     `json:"hasTheory"`
	Theory    Qty      `json:"theory"`
	TheorySeq int      `json:"theorySeq,omitempty"`
	Basis     string   `json:"basis,omitempty"`
	Issued    Qty      `json:"issued"` // issues less returns
	Lower     Qty      `json:"lower"`
	Upper     Qty      `json:"upper"`
	Variance  Qty      `json:"variance"` // issued less theory
	Status    Status   `json:"status"`
	Why       string   `json:"why"`
	Stale     string   `json:"stale,omitempty"` // a derived cement baseline whose concrete has since changed
}

// FloorLine is one floor and one material, summed over its elements.
type FloorLine struct {
	Floor    string   `json:"floor"`
	Material Material `json:"material"`
	Label    string   `json:"label"`
	Unit     string   `json:"unit"`
	Elements int      `json:"elements"`
	Flagged  int      `json:"flagged"` // element rows on this floor that are flagged
	Theory   Qty      `json:"theory"`
	Issued   Qty      `json:"issued"`
	Lower    Qty      `json:"lower"`
	Upper    Qty      `json:"upper"`
	Variance Qty      `json:"variance"`
	Status   Status   `json:"status"`
	Why      string   `json:"why"`
}

// MaterialLine is the variance report for one material across the site.
type MaterialLine struct {
	Material    Material `json:"material"`
	Label       string   `json:"label"`
	Unit        string   `json:"unit"`
	Theory      Qty      `json:"theory"`
	Lower       Qty      `json:"lower"`
	Upper       Qty      `json:"upper"`
	ToElements  Qty      `json:"toElements"`  // net issued to named elements
	Unallocated Qty      `json:"unallocated"` // net issued to no element
	Issued      Qty      `json:"issued"`      // the two together
	Received    Qty      `json:"received"`
	Store       Qty      `json:"store"` // received less issued: what should be in the store
	Variance    Qty      `json:"variance"`
	Flagged     int      `json:"flagged"`
	Status      Status   `json:"status"`
	Why         string   `json:"why"`
	Notes       []string `json:"notes"`
}

// AllowanceInForce is shown beside every verdict.
type AllowanceInForce struct {
	Class      Class      `json:"class"`
	Set        bool       `json:"set"`
	Allowance  Allowance  `json:"allowance"`
	Seq        int        `json:"seq,omitempty"`
	RecordedAt string     `json:"recordedAt,omitempty"`
	Previous   *Allowance `json:"previous,omitempty"`
}

// Report is the whole comparison.
type Report struct {
	Lines      []Line             `json:"lines"`
	Floors     []FloorLine        `json:"floors"`
	Materials  []MaterialLine     `json:"materials"`
	SteelTotal *MaterialLine      `json:"steelTotal,omitempty"`
	Allowances []AllowanceInForce `json:"allowances"`
	LookAlikes []string           `json:"lookAlikes"`
	Counts     map[Status]int     `json:"counts"`
	Entries    int                `json:"entries"`
}

type pair struct {
	element  string
	material Material
}

// Build replays the effective entries into the report. Nothing it shows is
// stored: every total is summed afresh from the book each time.
func Build(b *Book) Report {
	eff := b.Effective()
	theory := map[pair]Entry{}
	issued := map[pair]Qty{}
	touched := map[pair]bool{}
	received := map[Material]Qty{}
	currentConcrete := map[string]int{}
	for _, e := range eff {
		k := pair{e.Element, e.Material}
		switch e.Kind {
		case KindTheory:
			theory[k] = e
			touched[k] = true
			if e.Material == "concrete" {
				currentConcrete[e.Element] = e.Seq
			}
		case KindIssue:
			issued[k] += e.Qty
			touched[k] = true
		case KindReturn:
			issued[k] -= e.Qty
			touched[k] = true
		case KindReceipt:
			received[e.Material] += e.Qty
		}
	}

	allow := map[Class]*Allowance{}
	rep := Report{Lines: []Line{}, Floors: []FloorLine{}, Materials: []MaterialLine{}, LookAlikes: b.LookAlikes(),
		Counts: map[Status]int{}, Entries: len(b.Entries)}
	for _, c := range Classes {
		in := AllowanceInForce{Class: c}
		if e, ok := b.CurrentAllowance(c); ok {
			a := *e.Allowance
			allow[c] = &a
			in.Set, in.Allowance, in.Seq, in.RecordedAt = true, a, e.Seq, e.RecordedAt.Format("2006-01-02 15:04 UTC")
			for i := e.Seq - 2; i >= 0; i-- {
				p := b.Entries[i]
				if p.Kind == KindAllowance && p.Class == c && p.Allowance != nil {
					prev := *p.Allowance
					in.Previous = &prev
					break
				}
			}
		}
		rep.Allowances = append(rep.Allowances, in)
	}

	// element lines, in element order then material order
	elementOrder := map[string]int{}
	for i, el := range b.Elements {
		elementOrder[el.ID] = i
	}
	keys := []pair{}
	for k := range touched {
		if k.element != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].element != keys[j].element {
			return elementOrder[keys[i].element] < elementOrder[keys[j].element]
		}
		return keys[i].material.order() < keys[j].material.order()
	})
	for _, k := range keys {
		el, _ := b.Element(k.element)
		info, _ := k.material.Info()
		t, has := theory[k]
		line := Line{ElementID: el.ID, Element: el.Name, Floor: el.Floor, Complete: el.Complete,
			Material: k.material, Label: info.Label, Unit: info.Unit,
			HasTheory: has, Theory: t.Qty, TheorySeq: t.Seq, Basis: t.Basis, Issued: issued[k]}
		line.Variance = line.Issued - line.Theory
		line.Lower, line.Upper, line.Status, line.Why = judge(allow[info.Class], has, line.Theory, line.Issued, el.Complete, info)
		if has && t.FromConcrete != 0 && currentConcrete[k.element] != t.FromConcrete {
			line.Stale = fmt.Sprintf("worked out from concrete baseline #%d, which is no longer in force: work the cement out again", t.FromConcrete)
		}
		rep.Counts[line.Status]++
		rep.Lines = append(rep.Lines, line)
	}

	// floor lines
	type fk struct {
		floor    string
		material Material
	}
	floorName := map[string]string{}
	floorOrder := []string{}
	for _, el := range b.Elements {
		if _, seen := floorName[Key(el.Floor)]; !seen {
			floorName[Key(el.Floor)] = el.Floor
			floorOrder = append(floorOrder, Key(el.Floor))
		}
	}
	type acc struct {
		line     FloorLine
		hasT     bool
		complete bool
	}
	floors := map[fk]*acc{}
	for _, l := range rep.Lines {
		el, _ := b.Element(l.ElementID)
		k := fk{Key(el.Floor), l.Material}
		a, ok := floors[k]
		if !ok {
			a = &acc{line: FloorLine{Floor: floorName[k.floor], Material: l.Material, Label: l.Label, Unit: l.Unit}, complete: true}
			floors[k] = a
		}
		a.line.Elements++
		a.line.Theory += l.Theory
		a.line.Issued += l.Issued
		a.hasT = a.hasT || l.HasTheory
		a.complete = a.complete && l.Complete
		if l.Status.Flagged() {
			a.line.Flagged++
		}
	}
	for _, f := range floorOrder {
		for _, info := range AllMaterials() {
			a, ok := floors[fk{f, info.Key}]
			if !ok {
				continue
			}
			l := a.line
			l.Variance = l.Issued - l.Theory
			l.Lower, l.Upper, l.Status, l.Why = judge(allow[info.Class], a.hasT, l.Theory, l.Issued, a.complete, info)
			if l.Flagged > 0 && !l.Status.Flagged() {
				l.Why += fmt.Sprintf(" The floor total hides %d flagged element row(s): see them above.", l.Flagged)
			}
			rep.Floors = append(rep.Floors, l)
		}
	}

	// material lines
	allComplete := map[Material]bool{}
	for _, l := range rep.Lines {
		if _, seen := allComplete[l.Material]; !seen {
			allComplete[l.Material] = true
		}
		allComplete[l.Material] = allComplete[l.Material] && l.Complete
	}
	var steel *MaterialLine
	steelComplete := true
	for _, info := range AllMaterials() {
		m := MaterialLine{Material: info.Key, Label: info.Label, Unit: info.Unit, Notes: []string{}}
		hasT := false
		for _, l := range rep.Lines {
			if l.Material != info.Key {
				continue
			}
			m.Theory += l.Theory
			m.ToElements += l.Issued
			hasT = hasT || l.HasTheory
			if l.Status.Flagged() {
				m.Flagged++
			}
		}
		m.Unallocated = issued[pair{"", info.Key}]
		m.Received = received[info.Key]
		if !hasT && m.ToElements == 0 && m.Unallocated == 0 && m.Received == 0 && !touched[pair{"", info.Key}] {
			continue
		}
		complete, seen := allComplete[info.Key]
		complete = complete && seen
		m.Issued = m.ToElements + m.Unallocated
		m.Store = m.Received - m.Issued
		m.Variance = m.Issued - m.Theory
		m.Lower, m.Upper, m.Status, m.Why = judge(allow[info.Class], hasT, m.Theory, m.Issued, complete, info)
		annotate(&m, info)
		rep.Materials = append(rep.Materials, m)

		if info.Class == Steel {
			if steel == nil {
				steel = &MaterialLine{Material: "steel", Label: "Steel, all diameters", Unit: "kg", Notes: []string{}}
			}
			steel.Theory += m.Theory
			steel.ToElements += m.ToElements
			steel.Unallocated += m.Unallocated
			steel.Received += m.Received
			steel.Flagged += m.Flagged
			steelComplete = steelComplete && complete
		}
	}
	if steel != nil {
		steel.Issued = steel.ToElements + steel.Unallocated
		steel.Store = steel.Received - steel.Issued
		steel.Variance = steel.Issued - steel.Theory
		info := MaterialInfo{Class: Steel, Unit: "kg"}
		steel.Lower, steel.Upper, steel.Status, steel.Why = judge(allow[Steel], steel.Theory > 0, steel.Theory, steel.Issued, steelComplete, info)
		annotate(steel, info)
		steel.Notes = append(steel.Notes, "A subtotal only: one diameter over and another under can cancel here. The diameter rows above are what to act on.")
		rep.SteelTotal = steel
	}
	return rep
}

func annotate(m *MaterialLine, info MaterialInfo) {
	if m.Unallocated < 0 { // more back from general use than ever went to it: a misbooked return, or an invented one
		m.Status, m.Why = Negative, fmt.Sprintf("Returns booked to no element exceed issues to no element by %s %s: a return from an element was booked to no element, or an issue is missing.", -m.Unallocated, info.Unit)
	}
	if m.Unallocated > 0 {
		m.Notes = append(m.Notes, fmt.Sprintf("%s %s was issued to no element. It is counted in this total but no element row shows it.", m.Unallocated, info.Unit))
	}
	if m.Store < 0 {
		m.Notes = append(m.Notes, fmt.Sprintf("More issued than received, by %s %s: a receipt is missing from the book, or an issue is wrong.", -m.Store, info.Unit))
	} else if m.Received == 0 && m.Issued > 0 {
		m.Notes = append(m.Notes, "No receipts are recorded, so the store balance cannot be checked.")
	}
	if m.Flagged > 0 && !m.Status.Flagged() {
		m.Notes = append(m.Notes, fmt.Sprintf("The site total hides %d flagged element row(s).", m.Flagged))
	}
}

// judge gives the limits and the verdict for one quantity against its design.
func judge(a *Allowance, hasTheory bool, theory, issued Qty, complete bool, info MaterialInfo) (lower, upper Qty, s Status, why string) {
	u := info.Unit
	switch {
	case issued < 0:
		return 0, 0, Negative, fmt.Sprintf("Returns exceed issues by %s %s: an issue is missing or a return is wrong.", -issued, u)
	case !hasTheory && issued == 0:
		return 0, 0, NothingIssued, "No design quantity and nothing issued: nothing to judge."
	case !hasTheory:
		return 0, 0, NoBaseline, fmt.Sprintf("%s %s issued, but no design quantity is recorded, so nothing says how much was needed.", issued, u)
	case a == nil:
		return 0, 0, NoAllowance, fmt.Sprintf("No verdict: no allowance is set for %s. Set one under Allowances & settings.", info.Class)
	}
	lower, upper = a.Lower(theory), a.Upper(theory)
	switch {
	case issued == 0 && !complete:
		return lower, upper, NothingIssued, "No issue is recorded against this baseline yet. Nothing has been judged."
	case issued > upper:
		return lower, upper, Over, fmt.Sprintf("%s %s issued is %s %s over the limit of %s %s.", issued, u, issued-upper, u, upper, u)
	case complete && issued < lower:
		return lower, upper, Under, fmt.Sprintf("Marked finished, but %s %s issued is %s %s short of the least expected, %s %s: less placed than designed, or an issue was not recorded.", issued, u, lower-issued, u, lower, u)
	case complete:
		return lower, upper, Within, fmt.Sprintf("Inside %s to %s %s.", lower, upper, u)
	}
	return lower, upper, SoFar, fmt.Sprintf("Not marked finished. %s %s issued so far, limit %s %s. Shortfall is judged only once the element is marked finished.", issued, u, upper, u)
}
