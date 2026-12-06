package qgaccount

import (
	"context"
	"fmt"
	"math/big"
	"net/http"
	"strings"
)

type Balance struct {
	Currency  string `json:"currency"`
	Available string `json:"available"`
	Default   string `json:"default"`
	Bonus     string `json:"bonus"`
}

func (c *Client) Balance(ctx context.Context) (Balance, error) {
	var balance Balance
	if err := c.doJSON(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/balance", nil, &balance); err != nil {
		return Balance{}, err
	}
	return balance, nil
}

func FormatBRL(decimal string) (string, error) {
	amount, ok := new(big.Rat).SetString(strings.TrimSpace(decimal))
	if !ok {
		return "", fmt.Errorf("qg account: not a decimal amount: %q", decimal)
	}
	cents := new(big.Rat).Mul(amount, big.NewRat(100, 1))
	num, den := cents.Num(), cents.Denom()
	quo, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	twiceRem := new(big.Int).Abs(new(big.Int).Mul(rem, big.NewInt(2)))
	if twiceRem.CmpAbs(den) >= 0 {
		if cents.Sign() < 0 {
			quo.Sub(quo, big.NewInt(1))
		} else {
			quo.Add(quo, big.NewInt(1))
		}
	}
	sign := ""
	if quo.Sign() < 0 {
		sign = "-"
		quo.Abs(quo)
	}
	whole, fraction := new(big.Int).QuoRem(quo, big.NewInt(100), new(big.Int))
	wholeText := GroupThousands(whole.String())
	return fmt.Sprintf("R$ %s%s,%02d", sign, wholeText, fraction.Int64()), nil
}

func GroupThousands(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var out []byte
	for i, digit := range []byte(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, digit)
	}
	return string(out)
}
