package recon

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Kind is what an entry in the site book records.
type Kind string

const (
	// KindTheory sets (or revises) the design quantity of one material for
	// one element: from the BBS for steel, the BOQ for concrete, the mix
	// design for cement.
	KindTheory Kind = "theory"
	// KindReceipt is material received at site on a supplier's challan.
	KindReceipt Kind = "receipt"
	// KindIssue is material issued from the site store to an element, or to
	// no element in particular ("unallocated").
	KindIssue Kind = "issue"
	// KindReturn is material returned to the store from an element.
	KindReturn Kind = "return"
	// KindVoid cancels an earlier entry, with a reason.
	KindVoid Kind = "void"
	// KindAllowance records a change to the allowance of one material class.
	KindAllowance Kind = "allowance"
)

// Entry is one line of the site book. Entries are never edited or deleted:
// a mistake is put right by a new entry that names the one it replaces in
// Supersedes, and the old one stays visible, marked superseded.
type Entry struct {
	Seq        int       `json:"seq"`
	Kind       Kind      `json:"kind"`
	RecordedAt time.Time `json:"recordedAt"`         // when it was typed in, set by the tool
	Date       string    `json:"date,omitempty"`     // the challan or issue date the operator states
	Element    string    `json:"element,omitempty"`  // element ID; empty on an issue = unallocated
	Material   Material  `json:"material,omitempty"` // empty only on void and allowance entries
	Qty        Qty       `json:"qty"`                // in the material's own unit, thousandths
	Entered    string    `json:"entered,omitempty"`  // what was typed, e.g. "12 bags x 50 kg"
	Ref        string    `json:"ref,omitempty"`      // challan, issue slip or drawing number
	Party      string    `json:"party,omitempty"`    // supplier, or who took the issue
	Basis      string    `json:"basis,omitempty"`    // for a theory entry: where the figure came from
	Supersedes int       `json:"supersedes,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	// A cement baseline worked out from a concrete baseline keeps the seq of
	// that concrete entry and the cement content it used, so a later revision
	// of the concrete can be named as leaving the cement stale.
	FromConcrete int        `json:"fromConcrete,omitempty"`
	KgPerM3      Qty        `json:"kgPerM3,omitempty"`
	Class        Class      `json:"class,omitempty"`
	Allowance    *Allowance `json:"allowance,omitempty"`
}

// Element is one structural element: a slab, beam, column, footing, a
// staircase flight. Floor groups elements for the floor-level check.
type Element struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Floor    string `json:"floor"`
	Complete bool   `json:"complete"` // the operator says all its material is in
}

// Project holds the few settings that apply to the whole site.
type Project struct {
	Name  string `json:"name"`
	BagKg Qty    `json:"bagKg"` // mass of one cement bag, thousandths of a kg; 0 = not set
}

// Book is the whole site record.
type Book struct {
	Project  Project   `json:"project"`
	Elements []Element `json:"elements"`
	Entries  []Entry   `json:"entries"`
}

// New returns an empty book.
func New() *Book { return &Book{Elements: []Element{}, Entries: []Entry{}} }

// Normalise fills nil slices after loading, so the API never sends null.
func (b *Book) Normalise() {
	if b.Elements == nil {
		b.Elements = []Element{}
	}
	if b.Entries == nil {
		b.Entries = []Entry{}
	}
}

// Key folds a name for matching: case, spaces and punctuation are dropped and
// leading zeros in a run of digits are ignored, so "Slab S-01", "slab s1" and
// "SLAB S 1" are one element.
func Key(s string) string {
	var b strings.Builder
	prevDigit := false
	pendingZero := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsDigit(r):
			if r == '0' && !prevDigit {
				pendingZero = true
				continue
			}
			pendingZero = false
			prevDigit = true
			b.WriteRune(r)
		case unicode.IsLetter(r):
			if pendingZero {
				b.WriteRune('0')
				pendingZero = false
			}
			prevDigit = false
			b.WriteRune(r)
		default:
			// punctuation and spaces neither end nor start a number
		}
	}
	if pendingZero {
		b.WriteRune('0')
	}
	return b.String()
}

func elementKey(floor, name string) string { return Key(floor) + "\x00" + Key(name) }

// Element finds an element by ID.
func (b *Book) Element(id string) (Element, bool) {
	for _, e := range b.Elements {
		if e.ID == id {
			return e, true
		}
	}
	return Element{}, false
}

// FindElement finds an element by floor and name, matched by Key.
func (b *Book) FindElement(floor, name string) (Element, bool) {
	want := elementKey(floor, name)
	for _, e := range b.Elements {
		if elementKey(e.Floor, e.Name) == want {
			return e, true
		}
	}
	return Element{}, false
}

// PutElement adds an element (empty ID) or changes one. A name that folds to
// one already on the same floor is refused: it is the same element typed
// another way, and two copies would split its material between them.
func (b *Book) PutElement(in Element) (Element, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Floor = strings.TrimSpace(in.Floor)
	if Key(in.Name) == "" {
		return Element{}, errors.New("give the element a name, such as Slab S1 or Column C4")
	}
	if Key(in.Floor) == "" {
		return Element{}, errors.New("give the floor or level, such as Ground, 1st or Terrace")
	}
	if len(in.Name) > 120 || len(in.Floor) > 60 {
		return Element{}, errors.New("that name is too long")
	}
	if other, ok := b.FindElement(in.Floor, in.Name); ok && other.ID != in.ID {
		return Element{}, fmt.Errorf("%q on %q is already here as %q: the same element typed another way", in.Name, in.Floor, other.Name)
	}
	if in.ID == "" {
		in.ID = fmt.Sprintf("E%d", len(b.Elements)+1)
		b.Elements = append(b.Elements, in)
		return in, nil
	}
	for i := range b.Elements {
		if b.Elements[i].ID == in.ID {
			b.Elements[i] = in
			return in, nil
		}
	}
	return Element{}, fmt.Errorf("no element %q", in.ID)
}

// SupersededBy maps the seq of each replaced entry to the seq that replaced it.
func (b *Book) SupersededBy() map[int]int {
	out := map[int]int{}
	for _, e := range b.Entries {
		if e.Supersedes != 0 {
			out[e.Supersedes] = e.Seq
		}
	}
	return out
}

// entry finds an entry by seq.
func (b *Book) entry(seq int) (Entry, bool) {
	if seq >= 1 && seq <= len(b.Entries) && b.Entries[seq-1].Seq == seq {
		return b.Entries[seq-1], true
	}
	for _, e := range b.Entries {
		if e.Seq == seq {
			return e, true
		}
	}
	return Entry{}, false
}

// Effective is every entry still in force: not superseded, and not a void.
// It does not depend on the order in which corrections were recorded.
func (b *Book) Effective() []Entry {
	gone := b.SupersededBy()
	out := []Entry{}
	for _, e := range b.Entries {
		if _, replaced := gone[e.Seq]; !replaced && e.Kind != KindVoid {
			out = append(out, e)
		}
	}
	return out
}

// CurrentTheory returns the baseline in force for one element and material.
func (b *Book) CurrentTheory(element string, m Material) (Entry, bool) {
	for _, e := range b.Effective() {
		if e.Kind == KindTheory && e.Element == element && e.Material == m {
			return e, true
		}
	}
	return Entry{}, false
}

// CurrentAllowance returns the allowance in force for a class: the most
// recently recorded one. ok is false until the operator has set one.
func (b *Book) CurrentAllowance(c Class) (Entry, bool) {
	for i := len(b.Entries) - 1; i >= 0; i-- {
		e := b.Entries[i]
		if e.Kind == KindAllowance && e.Class == c && e.Allowance != nil {
			return e, true
		}
	}
	return Entry{}, false
}

// ParseDate reads an ISO date.
func ParseDate(raw string) (time.Time, error) {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date: use the form 2026-12-29", raw)
	}
	return d, nil
}

// Append validates an entry, stamps its seq and recording time, and adds it.
// now is the moment of entry; "today" for the future-date check is taken from
// it, not from when the page was opened.
func (b *Book) Append(in Entry, now time.Time) (Entry, error) {
	in.Ref = strings.TrimSpace(in.Ref)
	in.Party = strings.TrimSpace(in.Party)
	in.Basis = strings.TrimSpace(in.Basis)
	in.Reason = strings.TrimSpace(in.Reason)
	in.Date = strings.TrimSpace(in.Date)
	for _, s := range []string{in.Ref, in.Party, in.Basis, in.Reason, in.Entered} {
		if len(s) > 300 {
			return Entry{}, errors.New("a text field is longer than 300 characters")
		}
	}
	if err := b.check(&in, now); err != nil {
		return Entry{}, err
	}
	in.Seq = len(b.Entries) + 1
	in.RecordedAt = now.UTC().Truncate(time.Second)
	b.Entries = append(b.Entries, in)
	return in, nil
}

func (b *Book) check(in *Entry, now time.Time) error {
	gone := b.SupersededBy()
	switch in.Kind {
	case KindAllowance:
		if in.Allowance == nil {
			return errors.New("no allowance given")
		}
		known := false
		for _, c := range Classes {
			known = known || c == in.Class
		}
		if !known {
			return fmt.Errorf("%q is not a material class", in.Class)
		}
		in.Allowance.Source = strings.TrimSpace(in.Allowance.Source)
		if in.Allowance.Source == "" {
			return errors.New("say where these figures come from: your contract clause, a published norm, or \"own estimate\"")
		}
		in.Element, in.Material, in.Qty, in.Supersedes = "", "", 0, 0
		return in.Allowance.Validate()

	case KindVoid:
		target, ok := b.entry(in.Supersedes)
		if !ok {
			return fmt.Errorf("there is no entry %d to cancel", in.Supersedes)
		}
		if by, replaced := gone[target.Seq]; replaced {
			return fmt.Errorf("entry %d was already replaced by entry %d; cancel that one instead", target.Seq, by)
		}
		if target.Kind == KindVoid || target.Kind == KindAllowance {
			return fmt.Errorf("entry %d cannot be cancelled: set a new allowance instead", target.Seq)
		}
		if in.Reason == "" {
			return errors.New("say why the entry is being cancelled")
		}
		in.Element, in.Material, in.Qty = target.Element, target.Material, 0
		return nil
	}

	if _, ok := in.Material.Info(); !ok {
		return fmt.Errorf("%q is not a material this tool knows", in.Material)
	}
	if in.Qty <= 0 {
		return errors.New("the quantity must be more than nought")
	}

	switch in.Kind {
	case KindTheory:
		if _, ok := b.Element(in.Element); !ok {
			return errors.New("choose the element this baseline belongs to")
		}
		if in.Basis == "" {
			return errors.New("say where the figure comes from, e.g. BBS rev B drawing S-201, or BOQ item 5.3")
		}
		in.Date = ""
		current, has := b.CurrentTheory(in.Element, in.Material)
		if in.Supersedes == 0 && has {
			in.Supersedes = current.Seq
		}
		if in.Supersedes != 0 {
			if !has || current.Seq != in.Supersedes {
				return fmt.Errorf("entry %d is not the baseline in force for that element and material", in.Supersedes)
			}
			if in.Reason == "" {
				return fmt.Errorf("this replaces the baseline of %s %s already recorded: say why (drawing revision, BOQ correction)", current.Qty, mustUnit(in.Material))
			}
		}
		return nil

	case KindReceipt, KindIssue, KindReturn:
		d, err := ParseDate(in.Date)
		if err != nil {
			return err
		}
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if d.After(today) {
			return fmt.Errorf("%s is after today (%s): enter the date on the challan or slip", in.Date, today.Format("2006-01-02"))
		}
		if d.Year() < 1990 {
			return fmt.Errorf("%s is too far in the past", in.Date)
		}
		if in.Kind == KindReceipt {
			in.Element = ""
			if in.Ref == "" {
				return errors.New("enter the supplier's challan number: a receipt without one cannot be traced back")
			}
		} else if in.Element != "" {
			if _, ok := b.Element(in.Element); !ok {
				return fmt.Errorf("no element %q", in.Element)
			}
		}
		if in.Supersedes != 0 {
			target, ok := b.entry(in.Supersedes)
			if !ok {
				return fmt.Errorf("there is no entry %d to correct", in.Supersedes)
			}
			if by, replaced := gone[target.Seq]; replaced {
				return fmt.Errorf("entry %d was already replaced by entry %d; correct that one instead", target.Seq, by)
			}
			if target.Kind != in.Kind {
				return fmt.Errorf("entry %d is a %s, not a %s: cancel it and record a new entry", target.Seq, target.Kind, in.Kind)
			}
			if in.Reason == "" {
				return errors.New("say why the entry is being corrected")
			}
		}
		in.Basis, in.FromConcrete, in.KgPerM3 = "", 0, 0
		return nil
	}
	return fmt.Errorf("%q is not a kind of entry", in.Kind)
}

func mustUnit(m Material) string {
	info, _ := m.Info()
	return info.Unit
}

// DeriveCement works out a cement baseline from the concrete baseline in
// force for the element and the cement content of its mix design, in kg per
// cubic metre: m3 x kg/m3, rounded half up to the gram. It returns the entry
// ready to Append; it does not append it.
func (b *Book) DeriveCement(element string, kgPerM3 Qty, basis, reason string) (Entry, error) {
	concrete, ok := b.CurrentTheory(element, "concrete")
	if !ok {
		return Entry{}, errors.New("record the element's concrete baseline first; the cement is worked out from it")
	}
	if kgPerM3 <= 0 {
		return Entry{}, errors.New("the cement content must be more than nought kg per cubic metre")
	}
	basis = strings.TrimSpace(basis)
	if basis == "" {
		return Entry{}, errors.New("name the mix design, e.g. M20 site-mixed, mix design report of 3 Nov")
	}
	kg := mulRoundHalfUp(concrete.Qty, kgPerM3)
	return Entry{
		Kind: KindTheory, Element: element, Material: "cement", Qty: kg,
		Entered:      fmt.Sprintf("%s m3 x %s kg/m3", concrete.Qty, kgPerM3),
		Basis:        fmt.Sprintf("%s; from concrete baseline #%d", basis, concrete.Seq),
		Reason:       reason,
		FromConcrete: concrete.Seq, KgPerM3: kgPerM3,
	}, nil
}

// LookAlikes lists pairs of elements on the same floor whose names are close
// but not the same after folding: the digits match and the letters differ by
// one or two edits ("Colum C1" and "Column C1"). Each may be one element typed
// two ways, which would split its material between two rows.
func (b *Book) LookAlikes() []string {
	out := []string{}
	for i, x := range b.Elements {
		for _, y := range b.Elements[i+1:] {
			if Key(x.Floor) != Key(y.Floor) {
				continue
			}
			xl, xd := splitKey(Key(x.Name))
			yl, yd := splitKey(Key(y.Name))
			if xd != yd || len(xl) < 4 || len(yl) < 4 {
				continue
			}
			if d := editDistance(xl, yl); d > 0 && d <= 2 {
				out = append(out, fmt.Sprintf("%q and %q on %s may be the same element typed two ways", x.Name, y.Name, x.Floor))
			}
		}
	}
	sort.Strings(out)
	return out
}

func splitKey(k string) (letters, digits string) {
	var l, d strings.Builder
	for _, r := range k {
		if unicode.IsDigit(r) {
			d.WriteRune(r)
			l.WriteRune('#')
		} else {
			l.WriteRune(r)
		}
	}
	return l.String(), d.String()
}

func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur := make([]int, len(br)+1)
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(br)]
}

// Validate checks a book read from disk before it is trusted: entries in
// sequence, every correction pointing back at one earlier entry, every element
// and material known. A hand-edited or damaged file is refused rather than
// opened as a quietly different record.
func (b *Book) Validate() error {
	ids := map[string]bool{}
	for _, el := range b.Elements {
		if el.ID == "" || ids[el.ID] {
			return fmt.Errorf("element %q is missing its ID or appears twice", el.Name)
		}
		ids[el.ID] = true
	}
	replaced := map[int]bool{}
	for i, e := range b.Entries {
		if e.Seq != i+1 {
			return fmt.Errorf("entry %d is numbered %d: entries are out of sequence", i+1, e.Seq)
		}
		if e.Supersedes != 0 {
			if e.Supersedes < 1 || e.Supersedes >= e.Seq || replaced[e.Supersedes] {
				return fmt.Errorf("entry %d replaces entry %d, which is not an earlier entry still in force", e.Seq, e.Supersedes)
			}
			replaced[e.Supersedes] = true
		}
		if e.Element != "" && !ids[e.Element] {
			return fmt.Errorf("entry %d names element %q, which is not in the file", e.Seq, e.Element)
		}
		if e.Qty < 0 {
			return fmt.Errorf("entry %d has a negative quantity", e.Seq)
		}
		switch e.Kind {
		case KindAllowance:
			if e.Allowance == nil || e.Allowance.Validate() != nil {
				return fmt.Errorf("entry %d is an allowance without valid figures", e.Seq)
			}
		case KindVoid:
			if e.Supersedes == 0 {
				return fmt.Errorf("entry %d cancels nothing", e.Seq)
			}
		case KindTheory, KindReceipt, KindIssue, KindReturn:
			if _, ok := e.Material.Info(); !ok {
				return fmt.Errorf("entry %d is for an unknown material %q", e.Seq, e.Material)
			}
		default:
			return fmt.Errorf("entry %d is of unknown kind %q", e.Seq, e.Kind)
		}
	}
	return nil
}
