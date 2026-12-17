package lab

import (
	"math"
	"sort"
)

type MarketOverview struct {
	AvgTransPrice        float64          `json:"avgTransPrice"`
	AvgBaseListings      float64          `json:"avgBaseListings"`
	ActiveGems           int              `json:"activeGems"`
	MostVolatileColor    string           `json:"mostVolatileColor"`
	MostVolatileCV       float64          `json:"mostVolatileCV"`
	MostStableColor      string           `json:"mostStableColor"`
	MostStableCV         float64          `json:"mostStableCV"`
	TemporalMode         string           `json:"temporalMode"`
	DivineRate           float64          `json:"divineRate"`
	SellConfidenceSpread map[string]int   `json:"sellConfidenceSpread"`
	SignalDistribution   map[string]int   `json:"signalDistribution"`
	Offerings            []OfferingTiming `json:"offerings,omitempty"`
}

func BuildMarketOverview(features []GemFeature, signals []GemSignal, market *MarketContext, divineChaosRate float64, offerings []OfferingTiming) MarketOverview {
	resp := MarketOverview{
		TemporalMode:         "none",
		DivineRate:           math.Round(divineChaosRate),
		SellConfidenceSpread: map[string]int{"SAFE": 0, "FAIR": 0, "RISKY": 0},
		SignalDistribution:   map[string]int{"STABLE": 0, "UNCERTAIN": 0, "HERD": 0, "DUMPING": 0, "TRAP": 0},
		Offerings:            offerings,
	}
	if market != nil && market.TemporalMode != "" {
		resp.TemporalMode = market.TemporalMode
	}

	if len(features) > 0 {
		var totalPrice, totalListings float64
		colorCV := make(map[string][]float64)

		for _, feature := range features {
			totalPrice += feature.Chaos
			totalListings += float64(feature.Listings)
			if feature.GemColor != "" {
				colorCV[feature.GemColor] = append(colorCV[feature.GemColor], feature.CV)
			}
		}

		resp.ActiveGems = len(features)
		resp.AvgTransPrice = math.Round(totalPrice / float64(len(features)))
		resp.AvgBaseListings = math.Round(totalListings / float64(len(features)))

		type colorStat struct {
			color string
			avgCV float64
		}
		var stats []colorStat
		for color, cvs := range colorCV {
			sum := 0.0
			for _, cv := range cvs {
				sum += cv
			}
			stats = append(stats, colorStat{color, math.Round(sum / float64(len(cvs)))})
		}
		sort.Slice(stats, func(i, j int) bool {
			if stats[i].avgCV == stats[j].avgCV {
				return stats[i].color < stats[j].color
			}
			return stats[i].avgCV > stats[j].avgCV
		})
		if len(stats) > 0 {
			resp.MostVolatileColor = stats[0].color
			resp.MostVolatileCV = stats[0].avgCV
			resp.MostStableColor = stats[len(stats)-1].color
			resp.MostStableCV = stats[len(stats)-1].avgCV
		}
	}

	for _, signal := range signals {
		if signal.SellConfidence != "" {
			resp.SellConfidenceSpread[signal.SellConfidence]++
		}
		if signal.Signal != "" {
			resp.SignalDistribution[signal.Signal]++
		}
	}

	return resp
}
