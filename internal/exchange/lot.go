package exchange

import (
	"math"
	"math/big"
)

// executionRun owns run sizing for both storage and display. Sell proceeds
// constrain the lot; the entry is paid once per lot in whole quote units.
func executionRun(play Play) (flips, investment float64) {
	lot, cost := executionLot(play)
	if lot == nil {
		return math.Inf(1), math.Inf(1)
	}
	units, _ := new(big.Float).SetInt(lot).Float64()
	lots := 1.0
	if play.ExpectedRoi > 0 && !math.IsInf(play.ExpectedRoi, 0) {
		lots = math.Max(1, math.Ceil(math.Ceil(ScaleTargetChaos/play.ExpectedRoi)/units))
	}
	return lots * units, lots * cost
}

func executionLot(play Play) (*big.Int, float64) {
	if len(play.Legs) < 2 {
		return nil, math.Inf(1)
	}
	entry := executionPrice(play.Legs[0], true)
	if entry == nil {
		return nil, math.Inf(1)
	}
	lot := big.NewInt(1)
	proceeds := big.NewRat(1, 1)
	for _, leg := range play.Legs[1:] {
		price := executionPrice(leg, false)
		if price == nil {
			return nil, math.Inf(1)
		}
		proceeds.Mul(proceeds, price)
		denominator := proceeds.Denom()
		gcd := new(big.Int).GCD(nil, nil, lot, denominator)
		lot.Mul(new(big.Int).Quo(lot, gcd), denominator)
	}

	// Investment already embeds the scored hour's quote valuation; fixture
	// plays can lack quote IDs, and a later result rate can describe another hour.
	rawEntry := play.Legs[0].Price * (1 + play.Legs[0].Tick)
	rate := play.Investment / rawEntry
	if rawEntry <= 0 || math.IsNaN(rawEntry) || math.IsInf(rawEntry, 0) || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return nil, math.Inf(1)
	}
	quote := new(big.Rat).Mul(entry, new(big.Rat).SetInt(lot))
	whole, remainder := new(big.Int), new(big.Int)
	whole.QuoRem(quote.Num(), quote.Denom(), remainder)
	if remainder.Sign() > 0 {
		whole.Add(whole, big.NewInt(1))
	}
	quoteCost, _ := new(big.Float).SetInt(whole).Float64()
	return lot, quoteCost * rate
}

func executionPrice(leg Leg, buy bool) *big.Rat {
	if leg.PriceItemQty <= 0 || leg.PriceQuoteQty <= 0 {
		return nil
	}
	quote, items := big.NewInt(leg.PriceQuoteQty), big.NewInt(leg.PriceItemQty)
	step := big.NewInt(-1)
	if buy {
		step.SetInt64(1)
	}
	if leg.PriceQuoteQty >= leg.PriceItemQty {
		quote.Add(quote, step)
	} else {
		items.Sub(items, step)
	}
	if quote.Sign() <= 0 {
		return nil
	}
	return new(big.Rat).SetFrac(quote, items)
}
