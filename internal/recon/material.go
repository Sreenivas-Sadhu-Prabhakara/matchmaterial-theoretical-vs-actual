package recon

import (
	"fmt"
	"strconv"
	"strings"
)

// Class groups materials that share one allowance: every steel diameter is
// judged against the steel allowance, but each diameter separately.
type Class string

const (
	Cement   Class = "cement"
	Concrete Class = "concrete"
	Steel    Class = "steel"
)

// Classes in the order the interface shows them.
var Classes = []Class{Cement, Concrete, Steel}

// SteelDiameters are the bar sizes the tool offers, in millimetres. Steel is
// compared diameter by diameter: an excess of 12 mm bar is not cancelled by a
// shortfall of 16 mm.
var SteelDiameters = []int{6, 8, 10, 12, 16, 20, 25, 28, 32, 36, 40}

// Material is a key such as "cement", "concrete" or "steel-12".
type Material string

// MaterialInfo describes one material for the interface.
type MaterialInfo struct {
	Key   Material `json:"key"`
	Class Class    `json:"class"`
	Label string   `json:"label"`
	Unit  string   `json:"unit"`  // the unit every quantity of it is kept in
	Units []string `json:"units"` // the units it may be typed in
}

// AllMaterials lists every material in display order.
func AllMaterials() []MaterialInfo {
	out := []MaterialInfo{
		{Key: "cement", Class: Cement, Label: "Cement", Unit: "kg", Units: []string{"kg", "bag"}},
		{Key: "concrete", Class: Concrete, Label: "Concrete", Unit: "m3", Units: []string{"m3"}},
	}
	for _, d := range SteelDiameters {
		out = append(out, MaterialInfo{Key: SteelKey(d), Class: Steel,
			Label: fmt.Sprintf("Steel %d mm", d), Unit: "kg", Units: []string{"kg", "t"}})
	}
	return out
}

// SteelKey is the material key for a bar diameter.
func SteelKey(dia int) Material { return Material("steel-" + strconv.Itoa(dia)) }

// Info looks a material up; ok is false for anything not in AllMaterials.
func (m Material) Info() (MaterialInfo, bool) {
	for _, info := range AllMaterials() {
		if info.Key == m {
			return info, true
		}
	}
	return MaterialInfo{}, false
}

func (m Material) order() int {
	for i, info := range AllMaterials() {
		if info.Key == m {
			return i
		}
	}
	return 1 << 20
}

// Label is the material's name, or the key itself if it is unknown.
func (m Material) Label() string {
	if info, ok := m.Info(); ok {
		return info.Label
	}
	return string(m)
}

// ToCanonical converts a typed quantity in unit into the material's own unit.
// bagKg is the project's cement bag mass (0 = not set); a bag cannot be
// converted until the operator has said how heavy their bag is, because bag
// sizes differ by country and brand. The note says how the figure was reached.
func ToCanonical(m Material, raw, unit string, bagKg Qty) (Qty, string, error) {
	info, ok := m.Info()
	if !ok {
		return 0, "", fmt.Errorf("%q is not a material this tool knows", m)
	}
	unit = strings.TrimSpace(strings.ToLower(unit))
	if unit == "m³" {
		unit = "m3"
	}
	allowed := false
	for _, u := range info.Units {
		allowed = allowed || u == unit
	}
	if !allowed {
		return 0, "", fmt.Errorf("%s is entered in %s, not %q", info.Label, strings.Join(info.Units, " or "), unit)
	}
	q, err := ParseQty(raw)
	if err != nil {
		return 0, "", err
	}
	switch unit {
	case "t":
		return q * 1000, fmt.Sprintf("%s t", q), nil
	case "bag":
		if bagKg <= 0 {
			return 0, "", fmt.Errorf("set the mass of one cement bag under Allowances & settings before entering cement in bags")
		}
		kg := mulRoundHalfUp(q, bagKg)
		return kg, fmt.Sprintf("%s bags x %s kg", q, bagKg), nil
	}
	return q, fmt.Sprintf("%s %s", q, unit), nil
}

// Allowance is how far actual consumption may sit from the design quantity
// before the tool flags it, all in basis points (1% = 100).
//
// Upper limit = design x (1 + Wastage) x (1 + Over).
// Lower limit = design x (1 + Wastage) x (1 - Under).
//
// Wastage is what is added to the design quantity to make the theoretical
// quantity (CPWD GCC 2023 clause 38(i)(b) adds 3% cutting wastage to steel);
// Over and Under are the permitted variation either side of it.
type Allowance struct {
	WastageBP int64  `json:"wastageBP"`
	OverBP    int64  `json:"overBP"`
	UnderBP   int64  `json:"underBP"`
	Source    string `json:"source"` // where the operator took the figures from
}

// Validate refuses an allowance that cannot be meant.
func (a Allowance) Validate() error {
	for name, v := range map[string]int64{"wastage": a.WastageBP, "over": a.OverBP, "under": a.UnderBP} {
		if v < 0 || v > 10000 {
			return fmt.Errorf("the %s percentage must be between 0 and 100", name)
		}
	}
	if a.UnderBP >= 10000 {
		return fmt.Errorf("an under-tolerance of 100%% would accept nothing issued at all")
	}
	return nil
}

// Upper is the most that may be issued against design before it is flagged
// as over. It is rounded down to the nearest 0.001 of a unit, which is exact
// for the comparison because issued quantities are whole milli-units.
func (a Allowance) Upper(design Qty) Qty { return scale(design, a.WastageBP, a.OverBP, false) }

// Lower is the least that may be issued against design on a finished element
// before it is flagged as under, rounded up for the same reason.
func (a Allowance) Lower(design Qty) Qty { return scale(design, a.WastageBP, -a.UnderBP, true) }

// Preset is a published set of allowances the operator may choose to load
// into the form. Nothing is applied until the operator saves it.
type Preset struct {
	ID     string              `json:"id"`
	Label  string              `json:"label"`
	Source string              `json:"source"`
	URL    string              `json:"url"`
	Values map[Class]Allowance `json:"values"`
	Note   string              `json:"note"`
}

// cpwdSource is quoted in full so the operator can find the page.
const cpwdSource = "CPWD General Conditions of Contract 2023 (Construction Works), Clause 38 and Schedule F"
const cpwdURL = "https://iitk.ac.in/iwd/file/2026/18-Civil-D2-2026-27/GCC-2023.pdf"

// Presets returns the published figures this tool carries. They are contract
// conditions for works let on CPWD's standard form, not law for a private
// site, and the interface says so.
func Presets() []Preset {
	steel := Allowance{WastageBP: 300, OverBP: 200, UnderBP: 200, Source: cpwdSource + ": steel = design incl. authorised laps and chairs + 3% cutting wastage, then 2% plus/minus, each diameter separately"}
	note := "Applies to works let on CPWD's General Conditions of Contract. Your own contract may set different figures, or none. Concrete is not set: Schedule F names cement, bitumen and steel, and says nil for all other materials. Cement theoretical quantities under Clause 38(i)(a) come from the Delhi Schedule of Rates constants, which this tool does not carry."
	return []Preset{
		{ID: "cpwd2023-upto25", Label: "CPWD GCC 2023, work put to tender at not more than Rs 25 lakh",
			Source: cpwdSource, URL: cpwdURL, Note: note,
			Values: map[Class]Allowance{Cement: {OverBP: 300, UnderBP: 300, Source: cpwdSource + ": cement 3% plus/minus (tender value not more than Rs 25 lakh)"}, Steel: steel}},
		{ID: "cpwd2023-over25", Label: "CPWD GCC 2023, work put to tender at more than Rs 25 lakh",
			Source: cpwdSource, URL: cpwdURL, Note: note,
			Values: map[Class]Allowance{Cement: {OverBP: 200, UnderBP: 200, Source: cpwdSource + ": cement 2% plus/minus (tender value more than Rs 25 lakh)"}, Steel: steel}},
	}
}
