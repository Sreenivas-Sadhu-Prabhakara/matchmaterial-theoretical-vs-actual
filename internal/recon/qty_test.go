package recon

import "testing"

func TestParseQtyAcceptsBothGroupings(t *testing.T) {
	for raw, want := range map[string]Qty{
		"1,00,000":      100_000_000,
		"100,000":       100_000_000,
		"12,34,567.125": 1_234_567_125,
		"1,234,567":     1_234_567_000,
		"1,000.5":       1_000_500,
		"0.001":         1,
		".5":            500,
		"007":           7_000,
		"  42 ":         42_000,
	} {
		got, err := ParseQty(raw)
		if err != nil || got != want {
			t.Errorf("ParseQty(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
}

// Trap 25: a comma that is not a well-formed thousands separator is refused,
// never stripped ("1,5" must not become 15).
func TestParseQtyRefusesMisplacedCommasAndJunk(t *testing.T) {
	for _, raw := range []string{"1,5", "80,50", "1,00,00", "1234,567", "12,3456", ",500", "1,000,", "1.5,0",
		"1.2345", "-3", "1e3", "", "1.2.3", "12.", "12 500", "₹100", "0x10", "1234567890"} {
		if q, err := ParseQty(raw); err == nil {
			t.Errorf("ParseQty(%q) accepted as %d", raw, q)
		}
	}
}

func TestQtyString(t *testing.T) {
	for q, want := range map[Qty]string{0: "0.000", 1: "0.001", 1_234_567_890: "1,234,567.890", -12_500: "-12.500", 999_999: "999.999"} {
		if got := q.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", q, got, want)
		}
	}
}

func TestParsePercent(t *testing.T) {
	for raw, want := range map[string]int64{"3": 300, "2.5": 250, "0": 0, "0.01": 1, "100": 10000, "2.5 %": 250} {
		if got, err := ParsePercent(raw); err != nil || got != want {
			t.Errorf("ParsePercent(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"101", "2,5", "1.234", "-1", "", "x", "1."} {
		if _, err := ParsePercent(raw); err == nil {
			t.Errorf("ParsePercent(%q) accepted", raw)
		}
	}
}

// Worked by hand: 1,000 kg design, CPWD steel. Theoretical = 1,000 x 1.03 =
// 1,030 kg; upper = 1,030 x 1.02 = 1,050.6 kg; lower = 1,030 x 0.98 = 1,009.4 kg.
func TestAllowanceLimitsAreExactAtTheBoundary(t *testing.T) {
	a := Allowance{WastageBP: 300, OverBP: 200, UnderBP: 200}
	if got := a.Upper(1_000_000); got != 1_050_600 {
		t.Fatalf("upper = %s, want 1,050.600", got)
	}
	if got := a.Lower(1_000_000); got != 1_009_400 {
		t.Fatalf("lower = %s, want 1,009.400", got)
	}
	info, _ := SteelKey(12).Info()
	for issued, want := range map[Qty]Status{1_050_600: Within, 1_050_601: Over, 1_009_400: Within, 1_009_399: Under} {
		if _, _, s, _ := judge(&a, true, 1_000_000, issued, true, info); s != want {
			t.Errorf("issued %s: %s, want %s", issued, s, want)
		}
	}
}

// Limits that do not land on a whole gram are rounded inward, which keeps the
// comparison exact because issues are whole grams.
func TestAllowanceRoundsInward(t *testing.T) {
	a := Allowance{OverBP: 250, UnderBP: 250}
	// 333.333 kg x 1.025 = 341.666325 kg -> upper 341.666; x 0.975 = 324.999675 -> lower 325.000
	if got := a.Upper(333_333); got != 341_666 {
		t.Errorf("upper = %s", got)
	}
	if got := a.Lower(333_333); got != 325_000 {
		t.Errorf("lower = %s", got)
	}
}

// Trap 22: one gram over a nil allowance is over, not rounded away.
func TestOneGramOverIsOver(t *testing.T) {
	a := Allowance{}
	info, _ := Material("cement").Info()
	if _, _, s, why := judge(&a, true, 10_000, 10_001, false, info); s != Over {
		t.Fatalf("status %s (%s)", s, why)
	}
}

func TestToCanonicalUnits(t *testing.T) {
	cases := []struct {
		m         Material
		raw, unit string
		bag, want Qty
	}{
		{"cement", "12", "bag", 50_000, 600_000},
		{"cement", "0.5", "bag", 42_500, 21_250},
		{"cement", "0.001", "bag", 42_500, 43}, // 42.5 g rounds half up to 43 g
		{"cement", "600", "kg", 0, 600_000},
		{SteelKey(12), "1.25", "t", 0, 1_250_000},
		{"concrete", "4.5", "m3", 0, 4_500},
		{"concrete", "4.5", "m³", 0, 4_500},
	}
	for _, c := range cases {
		got, _, err := ToCanonical(c.m, c.raw, c.unit, c.bag)
		if err != nil || got != c.want {
			t.Errorf("%s %s %s: %d, %v; want %d", c.raw, c.unit, c.m, got, err, c.want)
		}
	}
	if _, _, err := ToCanonical("cement", "12", "bag", 0); err == nil {
		t.Error("bags accepted with no bag mass set")
	}
	if _, _, err := ToCanonical("concrete", "12", "kg", 0); err == nil {
		t.Error("concrete accepted in kg")
	}
	if _, _, err := ToCanonical("cement", "1", "t", 0); err == nil {
		t.Error("cement accepted in tonnes")
	}
}
