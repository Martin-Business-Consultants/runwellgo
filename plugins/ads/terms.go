package ads

import (
	"math"
	"strconv"
)

// Terms are what a month's ad fee is: a minimum, a share of what was spent,
// or whichever of the two is greater (the default). The install's defaults
// are in Settings › Ads; a plan may set any of the three for its own work.
// Money is integer cents; a share of spend is a percent (20 for 20%), kept
// to two places.
type Terms struct {
	Rule         string
	MinimumCents int64
	Percent      float64
}

// rules are the fee rules, in the words the settings show.
var rules = map[string]string{
	"greater_of": "The minimum or the share of spend, whichever is greater",
	"flat":       "A flat fee (the minimum)",
	"percent":    "A share of spend only",
}

// ruleOrder is the rules as a form lists them.
var ruleOrder = []string{"greater_of", "flat", "percent"}

// bases say why the fee came to what it did.
var bases = map[string]string{"minimum": "Minimum", "flat": "Flat fee", "percent": "Share of spend"}

func newTerms(rule string, minimum int64, percent float64) Terms {
	if _, ok := rules[rule]; !ok {
		rule = "greater_of"
	}
	return Terms{Rule: rule, MinimumCents: minimum, Percent: percent}
}

// hundredths is the percent in hundredths of a point (20.5% is 2050), so
// the share is worked out in whole numbers.
func (t Terms) hundredths() int64 { return int64(math.Round(t.Percent * 100)) }

// ShareOf is the share of spend, rounded to the nearest cent (half up).
func (t Terms) ShareOf(spend int64) int64 {
	p := spend * t.hundredths()
	if p < 0 {
		return -((-p + 5000) / 10000)
	}
	return (p + 5000) / 10000
}

// FeeFor is the fee on spend and its basis.
func (t Terms) FeeFor(spend int64) (int64, string) {
	share := t.ShareOf(spend)
	switch t.Rule {
	case "flat":
		return t.MinimumCents, "flat"
	case "percent":
		return share, "percent"
	}
	if share > t.MinimumCents {
		return share, "percent"
	}
	return t.MinimumCents, "minimum"
}

// percentLabel is a percent as people write it: 20%, 12.5%.
func percentLabel(p float64) string {
	return strconv.FormatFloat(math.Round(p*100)/100, 'f', -1, 64) + "%"
}

// String is the terms in a phrase: "$1,000.00 a month or 20% of ad spend,
// whichever is greater".
func (t Terms) String() string {
	switch t.Rule {
	case "flat":
		return money(t.MinimumCents) + " a month"
	case "percent":
		return percentLabel(t.Percent) + " of ad spend"
	}
	return money(t.MinimumCents) + " a month or " + percentLabel(t.Percent) + " of ad spend, whichever is greater"
}

// explanation is how the terms came to the fee on spend, in a sentence.
func (t Terms) explanation(spend, fee int64, basis string) string {
	share, pct := t.ShareOf(spend), percentLabel(t.Percent)
	switch basis {
	case "flat":
		return "A flat fee of " + money(fee) + "."
	case "percent":
		if t.Rule == "percent" {
			return pct + " of " + money(spend) + " is " + money(share) + "."
		}
		return pct + " of " + money(spend) + " is " + money(share) + ", more than the " + money(t.MinimumCents) + " minimum."
	}
	return pct + " of " + money(spend) + " is " + money(share) + ", under the " + money(t.MinimumCents) + " minimum, so the minimum applies."
}
