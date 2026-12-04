package lab

import (
	"math"
	"os"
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
	figures := []struct{ name, phrase string }{
		{"HIGH ratio", "within " + glossPercent(1-high)},
		{"MID-HIGH ratio", "above " + glossPercent(midHigh/high) + " of HIGH"},
		{"MID ratio", "above " + glossPercent(mid)},
		{"FLOOR ratio", "below " + glossPercent(floor)},
		{"MaxHighStep", "HIGH moves at most " + glossPercent(tier.MaxHighStep)},
		{"tier-change margin going up", "over " + glossPercent(1/(1-margin)-1) + " above"},
		{"tier-change margin going down", "over " + glossPercent(1-1/(1+margin)) + " below"},
		{"Lab's cutoff entry price", "about " + glossChaos(labCutoff/(1-margin))},
		{"Lab's cutoff exit price", "below " + glossChaos(labCutoff/(1+margin))},
	}
	for _, path := range tierGlossFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		src := string(raw)
		start := strings.Index(src, "export const TIER_RULES")
		end := strings.Index(src, "export const SIGNAL_TOOLTIPS")
		if start < 0 || end <= start {
			t.Fatalf("%s: TIER_RULES / TIER_RULES_NOTE block not found", path)
		}
		gloss := src[start:end]
		for _, f := range figures {
			if !strings.Contains(gloss, f.phrase) {
				t.Errorf("%s: gloss for %s does not state %q", path, f.name, f.phrase)
			}
		}
	}
}
