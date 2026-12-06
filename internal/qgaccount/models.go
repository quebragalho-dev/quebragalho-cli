package qgaccount

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type ModelPricing struct {
	Currency    string `json:"currency"`
	Input       string `json:"input"`
	Output      string `json:"output"`
	CachedInput string `json:"cached_input"`
}

func (p *ModelPricing) UnmarshalJSON(data []byte) error {
	type pricing ModelPricing
	var wire struct {
		pricing
		InputCached *string `json:"input_cached"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*p = ModelPricing(wire.pricing)
	if wire.InputCached != nil {
		p.CachedInput = *wire.InputCached
	}
	return nil
}

type ModelCapabilities struct {
	Tools     bool `json:"tools"`
	Vision    bool `json:"vision"`
	Reasoning bool `json:"reasoning"`
	VisionSet bool `json:"-"`
}

func (capabilities *ModelCapabilities) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	var wire struct {
		Tools     bool  `json:"tools"`
		Vision    *bool `json:"vision"`
		Reasoning bool  `json:"reasoning"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	capabilities.Tools = wire.Tools
	capabilities.Reasoning = wire.Reasoning
	if wire.Vision != nil {
		capabilities.Vision = *wire.Vision
		capabilities.VisionSet = true
	}
	return nil
}

type ModelOffer struct {
	Type            string `json:"type"`
	DiscountPercent int    `json:"discount_percent"`
}

const (
	ModelTypeChat     = "chat"
	ModelTypeImage    = "image"
	ModelTypeVideo    = "video"
	ModelTypeDecision = "decision"
)

type ImagePriceEntry struct {
	Operation  string `json:"operation"`
	Resolution string `json:"resolution"`
	Currency   string `json:"currency"`
	Price      string `json:"price"`
}

type VideoPriceEntry struct {
	Resolution     string `json:"resolution"`
	Currency       string `json:"currency"`
	PricePerSecond string `json:"price_per_second"`
}

type ModelInfo struct {
	ID                 string            `json:"id"`
	OwnedBy            string            `json:"owned_by"`
	DisplayName        *string           `json:"display_name"`
	ContextLength      *int64            `json:"context_length"`
	MaxOutputTokens    *int64            `json:"max_output_tokens"`
	Capabilities       ModelCapabilities `json:"capabilities"`
	Description        *string           `json:"description"`
	AcceptsBonus       bool              `json:"accepts_bonus"`
	Pricing            ModelPricing      `json:"pricing"`
	PricingBRL         ModelPricing      `json:"pricing_brl"`
	Offer              *ModelOffer       `json:"offer"`
	Type               *string           `json:"type"`
	SupportedEndpoints []string          `json:"supported_endpoints"`
	InputModalities    []string          `json:"input_modalities"`
	OutputModalities   []string          `json:"output_modalities"`
	ImagePricing       []ImagePriceEntry `json:"image_pricing"`
	ImagePricingBRL    []ImagePriceEntry `json:"image_pricing_brl"`
	VideoPricing       []VideoPriceEntry `json:"video_pricing"`
	VideoPricingBRL    []VideoPriceEntry `json:"video_pricing_brl"`
}

func (m ModelInfo) ConversationUsable() bool {
	if m.Type == nil {
		return true
	}
	switch *m.Type {
	case "", ModelTypeChat:
		return true
	default:
		return false
	}
}

func (m ModelInfo) IsImageModel() bool {
	return m.Type != nil && *m.Type == ModelTypeImage
}

func ImageModels(models []ModelInfo) []ModelInfo {
	images := make([]ModelInfo, 0, len(models))
	for _, model := range models {
		if model.IsImageModel() {
			images = append(images, model)
		}
	}
	return images
}

func (m ModelInfo) IsVideoModel() bool {
	return m.Type != nil && *m.Type == ModelTypeVideo
}

func VideoModels(models []ModelInfo) []ModelInfo {
	videos := make([]ModelInfo, 0, len(models))
	for _, model := range models {
		if model.IsVideoModel() {
			videos = append(videos, model)
		}
	}
	return videos
}

func (c *Client) Models(ctx context.Context) ([]ModelInfo, error) {
	var payload struct {
		Data []ModelInfo `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/models", nil, &payload); err != nil {
		return nil, err
	}
	return payload.Data, nil
}
