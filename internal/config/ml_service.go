package config

import (
	"os"
	"strconv"
	"time"
)

type MLServiceConfig struct {
	BaseURL           string
	InternalToken     string
	WebhookHMACSecret string
	RequestTimeout    time.Duration
	Enabled           bool
}

func loadMLServiceConfig() MLServiceConfig {
	baseURL := os.Getenv("AI_SERVICE_BASE_URL")
	if baseURL == "" {
		baseURL = os.Getenv("ML_SERVICE_BASE_URL")
	}
	enabled := baseURL != ""
	if baseURL == "" {
		baseURL = "http://ai-service:8000"
	}
	token := os.Getenv("AI_SERVICE_TOKEN")
	if token == "" {
		token = os.Getenv("INTERNAL_API_TOKEN")
	}
	if token == "" {
		token = os.Getenv("ML_API_KEY")
	}
	requestTimeout := 5
	if v := os.Getenv("ML_SERVICE_REQUEST_TIMEOUT"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			requestTimeout = parsed
		}
	}
	return MLServiceConfig{
		BaseURL:           baseURL,
		InternalToken:     token,
		WebhookHMACSecret: os.Getenv("ML_SERVICE_WEBHOOK_HMAC_SECRET"),
		RequestTimeout:    time.Duration(requestTimeout) * time.Second,
		Enabled:           enabled,
	}
}
