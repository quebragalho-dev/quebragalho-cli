package qgaccount

import (
	"context"
	"net/http"
	"strings"
)

type KeyInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	KeyPrefix     string   `json:"key_prefix"`
	CreatedAt     string   `json:"created_at"`
	AllowedModels []string `json:"allowed_models"`
	Plan          KeyPlan  `json:"plan"`
}

type KeyPlan struct {
	Code string `json:"code"`
	Type string `json:"type"`
}

func (c *Client) Key(ctx context.Context) (KeyInfo, error) {
	var info KeyInfo
	if err := c.doJSON(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/key", nil, &info); err != nil {
		return KeyInfo{}, err
	}
	return info, nil
}
