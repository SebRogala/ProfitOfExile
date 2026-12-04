package lab

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"profitofexile/internal/price/tier"
)

var tierGlossFiles = []string{
	"../../frontend/src/lib/tooltips.ts",
	"../../desktop/src/lib/tooltips.ts",
}

func glossPercent(ratio float64) string {
	return strconv.FormatFloat(math.Round(ratio*100), 'f', -1, 64) + "%"
}

func glossChaos(chaos float64) string {
	return strconv.FormatFloat(math.Round(chaos*10)/10, 'f', -1, 64) + "c"
}

// keep:critical — silent: a tier retune leaves a client gloss stating a wrong
// threshold to players.
func TestKeepCritical_TierGlossesMatchTierConstants(t *testing.T) {
	high, midHigh, mid, floor, margin := tier.GlossRatios()
	// Lab's cutoff is Lab's policy, not a global tier figure.
	labCutoff := float64(labTierCutoffChaos)
	// key "" means the TIER_RULES_NOTE string; otherwise the TIER_RULES entry with that key.
	figures := []struct{ name, key, phrase string }{
		{"HIGH ratio", "HIGH", "within " + glossPercent(1-high)},
		{"MID-HIGH ratio", "'MID-HIGH'", "above " + glossPercent(midHigh/high) + " of HIGH"},
		{"MID ratio", "MID", "above " + glossPercent(mid)},
		{"FLOOR ratio", "FLOOR", "below " + glossPercent(floor)},
		{"MaxHighStep", "", "HIGH moves at most " + glossPercent(tier.MaxHighStep)},
		{"tier-change margin going up", "", "over " + glossPercent(1/(1-margin)-1) + " above"},
		{"tier-change margin going down", "", "over " + glossPercent(1-1/(1+margin)) + " below"},
		{"Lab's cutoff entry price", "", "about " + glossChaos(labCutoff/(1-margin))},
		{"Lab's cutoff exit price", "", "below " + glossChaos(labCutoff/(1+margin))},
	}
	note := regexp.MustCompile(`(?s)export const TIER_RULES_NOTE =\s*'([^']*)'`)
	for _, path := range tierGlossFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		src := string(raw)
		for _, f := range figures {
			re := note
			if f.key != "" {
				re = regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(f.key) + `: '([^']*)'`)
			}
			m := re.FindStringSubmatch(src)
			if m == nil {
				t.Errorf("%s: gloss for %s not found (key %q)", path, f.name, f.key)
				continue
			}
			if !strings.Contains(m[1], f.phrase) {
				t.Errorf("%s: gloss for %s does not state %q", path, f.name, f.phrase)
			}
		}
	}
}
