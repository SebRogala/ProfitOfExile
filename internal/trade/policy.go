package trade

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed policy.json
var policyJSON []byte

type tradePolicy struct {
	NormalMinSellers       int32
	ConcentratedMinSellers int32
	MonopolyMinTopListings int32
	MonopolyShare          struct {
		Numerator   int32
		Denominator int32
	}
	FreshBelowHours     int32
	AgingBelowHours     int32
	OutlierMedianFactor float64
	LevelPinnedFrom     int32
	QualityPinnedAt     int32
	folds               *strings.Replacer
}

var policy = func() tradePolicy {
	p, err := parsePolicy(policyJSON)
	if err != nil {
		panic(fmt.Errorf("trade policy: %w", err))
	}
	return p
}()

func parsePolicy(data []byte) (tradePolicy, error) {
	var p tradePolicy
	var shareJSON json.RawMessage
	var pairs [][]string
	if !utf8.Valid(data) {
		return p, fmt.Errorf("policy must be valid UTF-8")
	}
	if err := decodePolicyFields(data, map[string]any{
		"normalMinSellers":       &p.NormalMinSellers,
		"concentratedMinSellers": &p.ConcentratedMinSellers,
		"monopolyMinTopListings": &p.MonopolyMinTopListings,
		"monopolyShare":          &shareJSON,
		"freshBelowHours":        &p.FreshBelowHours,
		"agingBelowHours":        &p.AgingBelowHours,
		"outlierMedianFactor":    &p.OutlierMedianFactor,
		"levelPinnedFrom":        &p.LevelPinnedFrom,
		"qualityPinnedAt":        &p.QualityPinnedAt,
		"diacriticFolds":         &pairs,
	}); err != nil {
		return p, err
	}
	if err := decodePolicyFields(shareJSON, map[string]any{
		"numerator":   &p.MonopolyShare.Numerator,
		"denominator": &p.MonopolyShare.Denominator,
	}); err != nil {
		return p, fmt.Errorf("monopolyShare: %w", err)
	}
	if p.ConcentratedMinSellers <= 0 || p.NormalMinSellers <= p.ConcentratedMinSellers {
		return p, fmt.Errorf("seller thresholds must be positive and increasing")
	}
	share := p.MonopolyShare
	if p.MonopolyMinTopListings <= 0 || share.Numerator <= 0 || share.Numerator >= share.Denominator {
		return p, fmt.Errorf("monopoly requires a positive listing minimum and a share between zero and one")
	}
	const maxHours = math.MaxInt64 / int64(time.Hour)
	if p.FreshBelowHours <= 0 || p.AgingBelowHours <= p.FreshBelowHours || int64(p.AgingBelowHours) > maxHours {
		return p, fmt.Errorf("staleness thresholds must be positive, increasing duration hours")
	}
	if p.OutlierMedianFactor <= 0 || math.IsNaN(p.OutlierMedianFactor) || math.IsInf(p.OutlierMedianFactor, 0) {
		return p, fmt.Errorf("outlier median factor must be finite and positive")
	}
	if p.LevelPinnedFrom <= 0 || p.QualityPinnedAt <= 0 {
		return p, fmt.Errorf("market pins must be positive")
	}
	if len(pairs) == 0 {
		return p, fmt.Errorf("diacriticFolds must contain at least one pair")
	}
	folds := make([]string, 0, 2*len(pairs))
	seen := make(map[string]bool, len(pairs))
	for _, pair := range pairs {
		if len(pair) != 2 || utf8.RuneCountInString(pair[0]) != 1 || utf8.RuneCountInString(pair[1]) != 1 {
			return p, fmt.Errorf("diacritic fold must be a pair of single characters")
		}
		if pair[0] == string(utf8.RuneError) || pair[1] == string(utf8.RuneError) {
			return p, fmt.Errorf("diacritic fold must not contain a replacement character")
		}
		if seen[pair[0]] {
			return p, fmt.Errorf("duplicate diacritic fold for %q", pair[0])
		}
		seen[pair[0]] = true
		folds = append(folds, pair...)
	}
	p.folds = strings.NewReplacer(folds...)
	return p, nil
}

// Decode field names exactly once. Go's struct decoder also accepts alternate
// casing and repeated keys, which the desktop policy decoder rejects.
func decodePolicyFields(data []byte, fields map[string]any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return fmt.Errorf("expected a policy object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok {
			return fmt.Errorf("expected a policy field name")
		}
		field, found := fields[name]
		if !found {
			return fmt.Errorf("unknown or repeated policy field %q", name)
		}
		if err := decoder.Decode(field); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		delete(fields, name)
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("extra data after policy object")
	}
	if len(fields) != 0 {
		return fmt.Errorf("policy object is missing %d required fields", len(fields))
	}
	return nil
}

// The 20/20 market is distinct. Buyers shopping for a cheap gem treat
// levels below that breakpoint as interchangeable.
func (p tradePolicy) pinsLevel(level int) bool {
	return level >= int(p.LevelPinnedFrom)
}

// At zero quality, the gem competes with the full market for its level.
func (p tradePolicy) pinsQuality(quality int) bool {
	return quality == int(p.QualityPinnedAt)
}

// The GGG trade API returned 0 results for "Maelström" and 35 for "Maelstrom".
func stripDiacritics(name string) string {
	return policy.folds.Replace(name)
}
