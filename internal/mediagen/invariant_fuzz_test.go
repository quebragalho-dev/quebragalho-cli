package mediagen

import (
	"math/big"
	"strconv"
	"strings"
	"testing"
)

func fuzzDecimal(whole uint64, fraction uint64, places uint8, positiveNonzero bool) string {
	places = places%6 + 1
	scale := uint64(1)
	for i := uint8(0); i < places; i++ {
		scale *= 10
	}
	part := fraction % scale
	fractionText := strconv.FormatUint(part, 10)
	text := strconv.FormatUint(whole, 10) + "." + strings.Repeat("0", int(places)-len(fractionText)) + fractionText
	if positiveNonzero && whole == 0 && part == 0 {
		text = "0." + strings.Repeat("0", int(places)-1) + "1"
	}
	return text
}

func ratForInvariant(t *testing.T, value string) *big.Rat {
	t.Helper()
	rat, ok := new(big.Rat).SetString(value)
	if !ok {
		t.Fatalf("test generated invalid decimal %q", value)
	}
	return rat
}

func FuzzInvariantDecimalMoneyMathIsExact(f *testing.F) {
	f.Add(uint64(86), uint64(0), uint8(1), uint64(4635), uint64(0), uint8(4), uint8(6))
	f.Fuzz(func(t *testing.T, balanceWhole, balanceFraction uint64, balancePlaces uint8, priceWhole, priceFraction uint64, pricePlaces uint8, seconds uint8) {
		balance := fuzzDecimal(balanceWhole, balanceFraction, balancePlaces, false)
		price := fuzzDecimal(priceWhole, priceFraction, pricePlaces, true)
		difference, ok := subtractDecimals(balance, price)
		if !ok {
			t.Fatalf("subtractDecimals rejected generated valid decimals %q - %q", balance, price)
		}
		want := new(big.Rat).Sub(ratForInvariant(t, balance), ratForInvariant(t, price))
		if ratForInvariant(t, difference).Cmp(want) != 0 {
			t.Fatalf("subtractDecimals(%q,%q)=%q, want exact %s", balance, price, difference, want.RatString())
		}
		count := int(seconds%60) + 1
		product, ok := multiplyPrice(price, count)
		if !ok {
			t.Fatalf("multiplyPrice rejected generated valid price %q x %d", price, count)
		}
		wantProduct := new(big.Rat).Mul(ratForInvariant(t, price), big.NewRat(int64(count), 1))
		if ratForInvariant(t, product).Cmp(wantProduct) != 0 {
			t.Fatalf("multiplyPrice(%q,%d)=%q, want exact %s", price, count, product, wantProduct.RatString())
		}
	})
}
