package mercenary

import (
	"os"
	"sort"
	"strings"
	"testing"
)

// keep:critical — silent: the server rejects every upload of a family missing from its set.
func TestKnownFamilies_KeepCritical_MatchTheRustFamilyGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/families.golden")
	if err != nil {
		t.Fatalf("read the Rust family golden: %v", err)
	}
	want := make(map[string]struct{})
	for _, family := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		want[family] = struct{}{}
	}

	var missing, extra []string
	for family := range want {
		if _, ok := knownFamilies[family]; !ok {
			missing = append(missing, family)
		}
	}
	for family := range knownFamilies {
		if _, ok := want[family]; !ok {
			extra = append(extra, family)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Errorf("knownFamilies differs from the Rust family golden: missing %q, extra %q", missing, extra)
	}
}

// The count is asserted separately so a drift failure names the size change
// before it names 153 individual strings.
func TestKnownFamilies_CountMatchesTheRustFamilyGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/families.golden")
	if err != nil {
		t.Fatalf("read the Rust family golden: %v", err)
	}
	if got, want := KnownFamilyCount(), strings.Count(string(raw), "\n"); got != want {
		t.Fatalf("KnownFamilyCount() = %d, Rust family golden lists %d", got, want)
	}
}

// The derivation collapses grades onto one family. If it stopped, `Chain` would
// be three families and a tier-1 confirmation would no longer bootstrap tier 3.
func TestKnownFamilies_CollapseGradePrefixesOntoOneFamily(t *testing.T) {
	if _, ok := knownFamilies["Chain"]; !ok {
		t.Fatal("family \"Chain\" is absent; the grade prefixes are not being stripped")
	}
	for _, graded := range []string{"Lesser Chain", "Greater Chain", "Gilded Chain"} {
		if _, ok := knownFamilies[graded]; ok {
			t.Errorf("%q was kept as its own family; the grade word must be stripped", graded)
		}
	}
}

// The alias folds two display spellings onto one family. GGG names the tiers of
// one support `Lesser Increased Area of Effect (Tier 1)`,
// `Increased Area of Effect (Tier 2)` and `Greater Area of Effect (Tier 3)`, so
// the grade strip alone derived TWO families out of one support and the same
// art was uploaded under two keys — neither of which could then ever be matched
// (POE-211).
func TestKnownFamilies_FoldTheAliasedFamily(t *testing.T) {
	if _, ok := knownFamilies["Area of Effect"]; !ok {
		t.Error("family \"Area of Effect\" is absent; the fold has no destination")
	}
	if _, ok := knownFamilies["Increased Area of Effect"]; ok {
		t.Error("\"Increased Area of Effect\" is still its own family; the alias must fold it")
	}

	// The alias matches the whole name, never a prefix: `Increased Angle` is a
	// real Gilded-only support with no `Angle` sibling to fold onto.
	if _, ok := knownFamilies["Increased Angle"]; !ok {
		t.Error("\"Increased Angle\" was folded; the alias table is a closed list of whole names")
	}
	if _, ok := knownFamilies["Angle"]; ok {
		t.Error("\"Angle\" is not a vocabulary family; a prefix strip invented it")
	}
}

// A tier suffix is part of the display text, never part of the family.
func TestKnownFamilies_CarryNoTierSuffix(t *testing.T) {
	for family := range knownFamilies {
		if strings.Contains(family, "(Tier ") {
			t.Errorf("family %q still carries a tier suffix", family)
		}
	}
}
