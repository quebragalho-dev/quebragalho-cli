package mediagen

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

type Estimate struct {
	ModelID      string
	DisplayName  string
	Resolution   string
	Seconds      int
	PriceUSD     string
	PriceBRL     string
	PaidAfterBRL string
}

func EstimateGenerate(model qgaccount.ModelInfo, resolution string, balance qgaccount.Balance) (Estimate, error) {
	if strings.TrimSpace(resolution) == "" {
		resolution = DefaultResolution
	}
	resolution = strings.TrimSpace(resolution)
	priceUSD, ok := imagePrice(model.ImagePricing, "generate", resolution)
	if !ok {
		return Estimate{}, fmt.Errorf("o modelo %s não tem preço publicado para gerar em %s. Sem preço, o qg não gera", modelLabel(model), resolution)
	}
	priceBRL, ok := imagePrice(model.ImagePricingBRL, "generate", resolution)
	if !ok {
		return Estimate{}, fmt.Errorf("o modelo %s não tem preço em reais para gerar em %s. Sem preço, o qg não gera", modelLabel(model), resolution)
	}
	after, ok := subtractDecimals(strings.TrimSpace(balance.Default), strings.TrimSpace(priceBRL))
	if !ok {
		return Estimate{}, fmt.Errorf("não foi possível ler o saldo pago. Tente de novo")
	}
	if strings.HasPrefix(after, "-") {
		return Estimate{}, fmt.Errorf("saldo recarregado insuficiente para gerar a imagem; bônus não vale para imagem e vídeo. Recarregue o saldo e tente de novo")
	}
	return Estimate{
		ModelID:      model.ID,
		DisplayName:  modelLabel(model),
		Resolution:   resolution,
		PriceUSD:     strings.TrimSpace(priceUSD),
		PriceBRL:     strings.TrimSpace(priceBRL),
		PaidAfterBRL: after,
	}, nil
}

func (e Estimate) ApprovalText() (string, error) {
	priceBRL, err := qgaccount.FormatBRL(e.PriceBRL)
	if err != nil {
		return "", fmt.Errorf("aprovação: preço inválido (%v)", err)
	}
	afterBRL, err := qgaccount.FormatBRL(e.PaidAfterBRL)
	if err != nil {
		return "", fmt.Errorf("aprovação: saldo inválido (%v)", err)
	}
	priceUSD, err := formatUSD(e.PriceUSD)
	if err != nil {
		return "", fmt.Errorf("aprovação: preço em dólar inválido (%v)", err)
	}
	if e.Seconds > 0 {
		return fmt.Sprintf("Gerar vídeo\nmodelo: %s (%s)\nduração: %ds\nresolução: %s\npreço: %s (%s)\nsaldo pago depois: %s",
			e.DisplayName, e.ModelID, e.Seconds, e.Resolution, priceBRL, priceUSD, afterBRL), nil
	}
	return fmt.Sprintf("Gerar imagem\nmodelo: %s (%s)\nresolução: %s\npreço: %s (%s)\nsaldo pago depois: %s",
		e.DisplayName, e.ModelID, e.Resolution, priceBRL, priceUSD, afterBRL), nil
}

func multiplyPrice(price string, seconds int) (string, bool) {
	rate, ok := parsePrice(price)
	if !ok || seconds <= 0 {
		return "", false
	}
	total := new(big.Rat).Mul(rate, big.NewRat(int64(seconds), 1))
	text := total.FloatString(maxDecimalPlaces(price))
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if text == "" || text == "-0" {
		text = "0"
	}
	return text, true
}

func subtractDecimals(minuend, subtrahend string) (string, bool) {
	a, ok := parseBalance(minuend)
	if !ok {
		return "", false
	}
	b, ok := parsePrice(subtrahend)
	if !ok {
		return "", false
	}
	diff := new(big.Rat).Sub(a, b)
	text := diff.FloatString(maxDecimalPlaces(minuend, subtrahend))
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if text == "" || text == "-0" {
		text = "0"
	}
	return text, true
}

func maxDecimalPlaces(values ...string) int {
	places := 0
	for _, value := range values {
		if _, fraction, found := strings.Cut(strings.TrimSpace(value), "."); found && len(fraction) > places {
			places = len(fraction)
		}
	}
	return places
}

func imagePrice(rows []qgaccount.ImagePriceEntry, operation, resolution string) (string, bool) {
	for _, row := range rows {
		if !strings.EqualFold(strings.TrimSpace(row.Operation), operation) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(row.Resolution), resolution) {
			continue
		}
		if _, ok := parsePrice(row.Price); !ok {
			continue
		}
		return strings.TrimSpace(row.Price), true
	}
	return "", false
}

func modelLabel(model qgaccount.ModelInfo) string {
	if model.DisplayName != nil && strings.TrimSpace(*model.DisplayName) != "" {
		return strings.TrimSpace(*model.DisplayName)
	}
	return model.ID
}

var plainDecimal = regexp.MustCompile(`^\d+(\.\d+)?$`)
var signedDecimal = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

func parsePrice(value string) (*big.Rat, bool) {
	value = strings.TrimSpace(value)
	if !plainDecimal.MatchString(value) {
		return nil, false
	}
	amount, ok := new(big.Rat).SetString(value)
	if !ok || amount.Sign() <= 0 {
		return nil, false
	}
	return amount, true
}

func parseBalance(value string) (*big.Rat, bool) {
	value = strings.TrimSpace(value)
	if !signedDecimal.MatchString(value) {
		return nil, false
	}
	amount, ok := new(big.Rat).SetString(value)
	if !ok {
		return nil, false
	}
	return amount, true
}

func formatUSD(decimal string) (string, error) {
	amount, ok := parsePrice(decimal)
	if !ok {
		return "", fmt.Errorf("not a decimal amount: %q", decimal)
	}
	return "US$ " + strings.Replace(amount.FloatString(2), ".", ",", 1), nil
}
