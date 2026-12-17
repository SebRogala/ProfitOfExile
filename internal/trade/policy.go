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
	NormalMinSellers       int32 `json:"normalMinSellers"`
	ConcentratedMinSellers int32 `json:"concentratedMinSellers"`
	MonopolyMinTopListings int32 `json:"monopolyMinTopListings"`
	MonopolyShare          struct {
		Numerator   int32 `json:"numerator"`
		Denominator int32 `json:"denominator"`
	} `json:"monopolyShare"`
	FreshBelowHours     int32   `json:"freshBelowHours"`
	AgingBelowHours     int32   `json:"agingBelowHours"`
	OutlierMedianFactor float64 `json:"outlierMedianFactor"`
	LevelPinnedFrom     int32   `json:"levelPinnedFrom"`
	QualityPinnedAt     int32   `json:"qualityPinnedAt"`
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
	var document struct {
		tradePolicy
		DiacriticFolds [][]string `json:"diacriticFolds"`
	}
	if !utf8.Valid(data) {
		return tradePolicy{}, fmt.Errorf("policy must be valid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return tradePolicy{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return tradePolicy{}, fmt.Errorf("extra data after policy object")
	}
	p := document.tradePolicy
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
	if len(document.DiacriticFolds) == 0 {
		return p, fmt.Errorf("diacriticFolds must contain at least one pair")
	}
	folds := make([]string, 0, 2*len(document.DiacriticFolds))
	seen := make(map[string]bool, len(document.DiacriticFolds))
	for _, pair := range document.DiacriticFolds {
		if len(pair) != 2 || utf8.RuneCountInString(pair[0]) != 1 || utf8.RuneCountInString(pair[1]) != 1 {
			return p, fmt.Errorf("diacritic fold must be a pair of single characters")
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

func (p tradePolicy) pinsLevel(level int) bool {
	return level >= int(p.LevelPinnedFrom)
}

func (p tradePolicy) pinsQuality(quality int) bool {
	return quality == int(p.QualityPinnedAt)
}

func stripDiacritics(name string) string {
	return policy.folds.Replace(name)
}
