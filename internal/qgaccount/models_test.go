package qgaccount

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModelsParsesNullableFieldsAndPricing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Fatalf("path = %q, want /models", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"deepseek-v4-pro","object":"model","owned_by":"DeepSeek","display_name":null,
			 "context_length":null,"max_output_tokens":null,
			 "capabilities":{"tools":true,"vision":false,"reasoning":true},
			 "description":null,"accepts_bonus":false,
			 "pricing":{"currency":"USD","input":"0.32","output":"0.97","cached_input":"0.033"},
			 "pricing_brl":{"currency":"BRL","input":"1.648","output":"4.9955","cached_input":"0.16995"},
			 "offer":null,"future_field":{"x":1}},
			{"id":"muse-spark","object":"model","owned_by":"QG","display_name":"Muse Spark",
			 "context_length":1000000,"max_output_tokens":64000,
			 "capabilities":{"tools":true,"vision":true,"reasoning":false},
			 "description":"fast","accepts_bonus":true,
			 "pricing":{"currency":"USD","input":"0.10","output":"0.40","cached_input":"0.01"},
			 "pricing_brl":{"currency":"BRL","input":"0.5","output":"2.0","cached_input":"0.05"},
			 "offer":{"type":"relampago","discount_percent":20}}
		]}`))
	}))
	defer server.Close()

	client := NewClient(testKey)
	client.BaseURL = server.URL
	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2", len(models))
	}
	first := models[0]
	if first.ContextLength != nil || first.MaxOutputTokens != nil {
		t.Fatalf("null limits must stay nil, got %+v", first)
	}
	if first.DisplayName != nil || first.Description != nil {
		t.Fatalf("null strings must stay nil, got %+v", first)
	}
	if !first.Capabilities.Tools || first.Capabilities.Vision || !first.Capabilities.Reasoning {
		t.Fatalf("capabilities mismatch: %+v", first.Capabilities)
	}
	if first.Pricing.Input != "0.32" || first.Pricing.Output != "0.97" || first.Pricing.CachedInput != "0.033" || first.Pricing.Currency != "USD" {
		t.Fatalf("pricing mismatch: %+v", first.Pricing)
	}
	if first.PricingBRL.Input != "1.648" || first.PricingBRL.Currency != "BRL" {
		t.Fatalf("pricing_brl mismatch: %+v", first.PricingBRL)
	}
	if first.AcceptsBonus {
		t.Fatal("accepts_bonus = true, want false")
	}
	if first.Offer != nil {
		t.Fatalf("offer = %+v, want nil", first.Offer)
	}

	second := models[1]
	if second.ContextLength == nil || *second.ContextLength != 1000000 {
		t.Fatalf("context_length = %+v, want 1000000", second.ContextLength)
	}
	if second.MaxOutputTokens == nil || *second.MaxOutputTokens != 64000 {
		t.Fatalf("max_output_tokens = %+v, want 64000", second.MaxOutputTokens)
	}
	if second.DisplayName == nil || *second.DisplayName != "Muse Spark" {
		t.Fatalf("display_name = %+v", second.DisplayName)
	}
	if !second.AcceptsBonus {
		t.Fatal("accepts_bonus = false, want true")
	}
	if second.Offer == nil || second.Offer.Type != "relampago" || second.Offer.DiscountPercent != 20 {
		t.Fatalf("offer = %+v, want relampago 20", second.Offer)
	}
}

func TestVideoModelsFiltersCatalog(t *testing.T) {
	chat := ModelInfo{ID: "chat-1"}
	image := ModelInfo{ID: "img-1", Type: strptr(ModelTypeImage)}
	video := ModelInfo{ID: "vid-1", Type: strptr(ModelTypeVideo)}
	decision := ModelInfo{ID: "jev-1", Type: strptr(ModelTypeDecision)}
	if video.ConversationUsable() || !video.IsVideoModel() {
		t.Fatalf("video usability mismatch: %+v", video)
	}
	if chat.IsVideoModel() || image.IsVideoModel() || decision.IsVideoModel() {
		t.Fatal("only type video is a video model")
	}
	videos := VideoModels([]ModelInfo{chat, image, video, decision})
	if len(videos) != 1 || videos[0].ID != "vid-1" {
		t.Fatalf("VideoModels = %+v, want only vid-1", videos)
	}
	if got := VideoModels(nil); len(got) != 0 {
		t.Fatalf("VideoModels(nil) = %+v, want empty", got)
	}
}

func strptr(value string) *string { return &value }

func TestModelsOfferNullVersusZeroStayDistinct(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"a","capabilities":{},"pricing":{},"pricing_brl":{},"offer":null},
			{"id":"b","capabilities":{},"pricing":{},"pricing_brl":{},"offer":{"type":"relampago"}}
		]}`))
	}))
	defer server.Close()

	client := NewClient(testKey)
	client.BaseURL = server.URL
	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if models[0].Offer != nil {
		t.Fatalf("offer null became %+v", models[0].Offer)
	}
	if models[1].Offer == nil {
		t.Fatal("offer object became nil")
	}
	if models[1].Offer.DiscountPercent != 0 {
		t.Fatalf("missing discount_percent became %d, want 0 (unknown, not invented)", models[1].Offer.DiscountPercent)
	}
}

func TestModelsReadsInputCachedWithoutLosingFreeRate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"model","context_length":null,"pricing":{"currency":"USD","input":"0.1","output":"0.2","input_cached":"0"},"pricing_brl":{"currency":"BRL","input":"0.5","output":"1","input_cached":"0.025"}}]}`))
	}))
	defer server.Close()
	client := NewClient(testKey)
	client.BaseURL = server.URL
	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if models[0].Pricing.CachedInput != "0" || models[0].PricingBRL.CachedInput != "0.025" {
		t.Fatalf("API cache prices discarded: %+v / %+v", models[0].Pricing, models[0].PricingBRL)
	}
}

func TestModelsParsesMediaTypesAndPricing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"muse-spark-1.3-contributor","object":"model","owned_by":"QG",
			 "capabilities":{"tools":true,"vision":true,"reasoning":true},
			 "accepts_bonus":true,
			 "pricing":{"currency":"USD","input":"0.09","output":"0.18","cached_input":"0.0018"},
			 "pricing_brl":{"currency":"BRL","input":"0.4635","output":"0.927","cached_input":"0.00927"}},
			{"id":"nano-banana-2","object":"model","owned_by":"Google",
			 "type":"image","supported_endpoints":["/v1/images/generations","/v1/images/edits"],
			 "input_modalities":["text"],"output_modalities":["image"],
			 "capabilities":{"tools":null,"vision":null,"reasoning":null},
			 "context_length":null,"accepts_bonus":false,
			 "pricing":null,
			 "pricing_brl":null,
			 "image_pricing":[{"operation":"generate","resolution":"1K","currency":"USD","price":"0.09"},
			                  {"operation":"edit","resolution":"1K","currency":"USD","price":"0.09"}],
			 "image_pricing_brl":[{"operation":"generate","resolution":"1K","currency":"BRL","price":"0.4635"}]},
			{"id":"minimax-h3","object":"model","owned_by":"MiniMax",
			 "type":"video","supported_endpoints":["/v1/videos"],
			 "input_modalities":["text"],"output_modalities":["video"],
			 "capabilities":{"tools":null,"vision":null,"reasoning":null},
			 "accepts_bonus":false,
			 "pricing":null,
			 "pricing_brl":null,
			 "video_pricing":[{"resolution":"768p","currency":"USD","price_per_second":"0.062"}],
			 "video_pricing_brl":[{"resolution":"768p","currency":"BRL","price_per_second":"0.3193"}]},
			{"id":"jev-1.14","object":"model","owned_by":"QG","type":"decision",
			 "capabilities":{"tools":false,"vision":false,"reasoning":false},
			 "accepts_bonus":true,
			 "pricing":{"currency":"USD","input":"0.042","output":"0","cached_input":"0"},
			 "pricing_brl":{"currency":"BRL","input":"0.2163","output":"0","cached_input":"0"}}
		]}`))
	}))
	defer server.Close()

	client := NewClient(testKey)
	client.BaseURL = server.URL
	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 4 {
		t.Fatalf("len(models) = %d, want 4", len(models))
	}
	byID := map[string]ModelInfo{}
	for _, model := range models {
		byID[model.ID] = model
	}

	chat := byID["muse-spark-1.3-contributor"]
	if chat.Type != nil {
		t.Fatalf("chat type = %+v, want nil (absent)", chat.Type)
	}
	if !chat.ConversationUsable() || chat.IsImageModel() {
		t.Fatalf("chat usability mismatch: %+v", chat)
	}
	if chat.ImagePricing != nil || chat.VideoPricing != nil {
		t.Fatalf("chat must not carry media pricing: %+v / %+v", chat.ImagePricing, chat.VideoPricing)
	}

	image := byID["nano-banana-2"]
	if image.Type == nil || *image.Type != ModelTypeImage {
		t.Fatalf("image type = %+v, want image", image.Type)
	}
	if image.ConversationUsable() || !image.IsImageModel() {
		t.Fatalf("image usability mismatch: %+v", image)
	}
	if len(image.SupportedEndpoints) != 2 || image.SupportedEndpoints[1] != "/v1/images/edits" {
		t.Fatalf("supported_endpoints = %+v", image.SupportedEndpoints)
	}
	if len(image.OutputModalities) != 1 || image.OutputModalities[0] != "image" {
		t.Fatalf("output_modalities = %+v", image.OutputModalities)
	}
	if len(image.ImagePricing) != 2 || image.ImagePricing[0].Price != "0.09" || image.ImagePricing[0].Operation != "generate" {
		t.Fatalf("image_pricing = %+v", image.ImagePricing)
	}
	if len(image.ImagePricingBRL) != 1 || image.ImagePricingBRL[0].Price != "0.4635" {
		t.Fatalf("image_pricing_brl = %+v", image.ImagePricingBRL)
	}
	if image.VideoPricing != nil || image.VideoPricingBRL != nil {
		t.Fatalf("image model must not carry video pricing: %+v", image.VideoPricing)
	}

	video := byID["minimax-h3"]
	if video.Type == nil || *video.Type != ModelTypeVideo {
		t.Fatalf("video type = %+v, want video", video.Type)
	}
	if video.ConversationUsable() || video.IsImageModel() {
		t.Fatalf("video usability mismatch: %+v", video)
	}
	if len(video.VideoPricing) != 1 || video.VideoPricing[0].PricePerSecond != "0.062" || video.VideoPricing[0].Resolution != "768p" {
		t.Fatalf("video_pricing = %+v", video.VideoPricing)
	}
	if len(video.VideoPricingBRL) != 1 || video.VideoPricingBRL[0].PricePerSecond != "0.3193" {
		t.Fatalf("video_pricing_brl = %+v", video.VideoPricingBRL)
	}

	decision := byID["jev-1.14"]
	if decision.Type == nil || *decision.Type != ModelTypeDecision {
		t.Fatalf("decision type = %+v, want decision", decision.Type)
	}
	if decision.ConversationUsable() || decision.IsImageModel() {
		t.Fatalf("decision usability mismatch: %+v", decision)
	}

	images := ImageModels(models)
	if len(images) != 1 || images[0].ID != "nano-banana-2" {
		t.Fatalf("ImageModels = %+v, want only nano-banana-2", images)
	}
	if got := ImageModels(nil); len(got) != 0 {
		t.Fatalf("ImageModels(nil) = %+v, want empty", got)
	}
}

func TestModelCapabilitiesTracksVisionPresence(t *testing.T) {
	cases := []struct {
		name       string
		payload    string
		wantSet    bool
		wantVision bool
	}{
		{name: "explicit true", payload: `{"id":"m","capabilities":{"vision":true}}`, wantSet: true, wantVision: true},
		{name: "explicit false", payload: `{"id":"m","capabilities":{"vision":false}}`, wantSet: true, wantVision: false},
		{name: "missing", payload: `{"id":"m","capabilities":{"tools":true}}`, wantSet: false, wantVision: false},
		{name: "null value", payload: `{"id":"m","capabilities":{"vision":null}}`, wantSet: false, wantVision: false},
		{name: "null capabilities", payload: `{"id":"m","capabilities":null}`, wantSet: false, wantVision: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var info ModelInfo
			if err := json.Unmarshal([]byte(tc.payload), &info); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if info.Capabilities.VisionSet != tc.wantSet || info.Capabilities.Vision != tc.wantVision {
				t.Fatalf("vision presence = set:%v value:%v, want set:%v value:%v", info.Capabilities.VisionSet, info.Capabilities.Vision, tc.wantSet, tc.wantVision)
			}
		})
	}
}
