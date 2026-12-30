package config

import (
	"os"
	"strconv"
)

// AnalyticsConfig holds self-hosted product analytics settings.
//
// ANALYTICS_ENABLED is the kill switch: when false the /analytics/events
// endpoint accepts requests but never stores them (and never blocks the
// caller). Defaults to enabled.
//
// ANALYTICS_SAMPLE_RATE (0..1) is the fraction of accepted events that are
// actually persisted; the rest are counted as accepted but dropped. Defaults
// to 1 (keep everything).
//
// ANALYTICS_RETENTION_DAYS is how long analytics_events rows are kept before
// the retention job deletes them. Defaults to 180 days.
type AnalyticsConfig struct {
	Enabled       bool
	SampleRate    float64
	RetentionDays int
}

func loadAnalyticsConfig() AnalyticsConfig {
	enabled := true
	if v := os.Getenv("ANALYTICS_ENABLED"); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			enabled = parsed
		}
	}

	sampleRate := 1.0
	if v := os.Getenv("ANALYTICS_SAMPLE_RATE"); v != "" {
		if parsed, err := strconv.ParseFloat(v, 64); err == nil {
			if parsed < 0 {
				parsed = 0
			}
			if parsed > 1 {
				parsed = 1
			}
			sampleRate = parsed
		}
	}

	retentionDays := 180
	if v := os.Getenv("ANALYTICS_RETENTION_DAYS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			retentionDays = parsed
		}
	}

	return AnalyticsConfig{
		Enabled:       enabled,
		SampleRate:    sampleRate,
		RetentionDays: retentionDays,
	}
}
