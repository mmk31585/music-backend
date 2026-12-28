package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type AuthConfig struct {
	JWTAccessSecret  string
	JWTRefreshSecret string
	AccessTTL        time.Duration
	RefreshTTL       time.Duration

	PasswordLoginEnabled bool
	OTPDevMode           bool

	// OTP configuration (additive; gating is done by callers, not here).
	OTPPepper              string
	OTPCodeTTL             time.Duration
	OTPResendMinInterval   time.Duration
	OTPMaxAttempts         int
	OTPRequestCapPerWindow int
	OTPRequestCapWindow    time.Duration

	// SMS provider configuration (additive; used by T-04 phone OTP flow).
	// SMSProvider defaults to "fake"; must be "fake" or "kavenegar".
	SMSProvider       string
	KavenegarAPIKey   string
	KavenegarTemplate string
	KavenegarSender   string

	// OTP abuse/cost protection limiter (additive; gated by LimiterEnabled,
	// default OFF so existing behavior is unchanged unless opted in).
	LimiterEnabled                      bool
	OTPResendCooldownSeconds            int
	OTPMaxSendsPerPhonePerWindow        int
	OTPMaxSendsPerPhoneWindowSeconds    int
	OTPLockoutEscalationDurations       []time.Duration
	OTPMaxSendsPerDevicePerHour         int
	OTPMaxSendsPerIPPerHour             int
	OTPMaxDistinctPhonesPerIPPerHour    int
	OTPGlobalMaxSendsPerHour            int
	OTPGlobalMaxSendsPerDay             int
	OTPVerifyMaxFailuresPerPhonePerHour int
	OTPVerifyLockDurationSeconds        int
	TrustedProxies                      []string

	// Session hardening (T-07).
	RefreshReuseGraceSeconds int // grace window for concurrent refresh reuse (default 10s)
	MaxActiveSessions        int // max active sessions per user (default 5)

	// Realtime / device registry configuration (T-14).
	RealtimeTicketTTLSeconds      int // WS ticket TTL in seconds (default 30)
	RealtimeMaxConnectionsPerUser int // max concurrent WS connections per user (default 100)
	RealtimeHeartbeatInterval     int // client heartbeat interval in seconds (default 15)
	RealtimeHeartbeatTimeout      int // offline after no heartbeat seconds (default 45)

	// Audit log (T-08).
	AuditLogEnabled bool // write security events to audit_logs table (default ON)

	// Home new-releases window (T-H2).
	// Home-section mode restricts new-releases to the last N days; View-All
	// mode has no window (young catalog must not empty View All).
	HomeNewReleasesWindowDays int // default 30 days

	// Home featured live cap (T-H3).
	// Max simultaneously live featured items.
	HomeFeaturedLiveCap int // default 20

	// Google OAuth (ID Token flow — public Web Client ID only).
	// Used to validate `aud` on Google ID tokens from Web GIS and Android Credential Manager.
	GoogleWebClientID string
}

func loadAuthConfig() AuthConfig {
	jwtAccessSecret := os.Getenv("JWT_ACCESS_SECRET")
	if jwtAccessSecret == "" || jwtAccessSecret == "change_me_access_secret" {
		panic("JWT_ACCESS_SECRET must be set to a strong random value (>= 32 bytes)")
	}
	jwtRefreshSecret := os.Getenv("JWT_REFRESH_SECRET")
	if jwtRefreshSecret == "" || jwtRefreshSecret == "change_me_refresh_secret" {
		panic("JWT_REFRESH_SECRET must be set to a strong random value (>= 32 bytes)")
	}
	accessTTL := 15
	if v := os.Getenv("JWT_ACCESS_TTL_MINUTES"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			accessTTL = parsed
		}
	}
	refreshTTL := 30
	if v := os.Getenv("JWT_REFRESH_TTL_DAYS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			refreshTTL = parsed
		}
	}

	// AUTH_PASSWORD_LOGIN_ENABLED — default ON (preserves current password auth).
	passwordLoginEnabled := true
	if v := os.Getenv("AUTH_PASSWORD_LOGIN_ENABLED"); v != "" {
		passwordLoginEnabled = parseAuthBool(v)
	}

	// AUTH_OTP_DEV_MODE — default OFF. Hard-fail at startup if enabled in
	// production, since dev-mode OTP bypasses real SMS delivery.
	appEnv := os.Getenv("APP_ENV")
	if appEnv == "" {
		appEnv = "development"
	}
	otpDevMode := false
	if v := os.Getenv("AUTH_OTP_DEV_MODE"); v != "" {
		otpDevMode = parseAuthBool(v)
	}
	if otpDevMode && appEnv == "production" {
		panic("AUTH_OTP_DEV_MODE is enabled but APP_ENV=production; refusing to start (dev-mode OTP bypasses SMS delivery)")
	}

	// AUTH_OTP_PEPPER — required for HMACing OTP codes. Panic at startup if
	// missing or shorter than 32 bytes so a weak pepper never reaches production.
	otpPepper := os.Getenv("AUTH_OTP_PEPPER")
	if otpPepper == "" || len(otpPepper) < 32 {
		panic("AUTH_OTP_PEPPER must be set to at least 32 bytes")
	}

	// SMS provider (T-04 slice 1). Defaults to "fake" so the phone OTP flow can
	// run in dev without a real provider. When phone OTP is enabled with
	// "kavenegar", all KAVENEGAR_* settings are required at startup.
	smsProvider := os.Getenv("SMS_PROVIDER")
	if smsProvider == "" {
		smsProvider = "fake"
	}
	if smsProvider != "fake" && smsProvider != "kavenegar" {
		panic("SMS_PROVIDER must be 'fake' or 'kavenegar'")
	}

	kavenegarAPIKey := os.Getenv("KAVENEGAR_API_KEY")
	kavenegarTemplate := os.Getenv("KAVENEGAR_TEMPLATE")
	kavenegarSender := os.Getenv("KAVENEGAR_SENDER")

	if smsProvider == "kavenegar" {
		if kavenegarAPIKey == "" || kavenegarTemplate == "" || kavenegarSender == "" {
			panic("KAVENEGAR_API_KEY, KAVENEGAR_TEMPLATE and KAVENEGAR_SENDER are required when SMS_PROVIDER=kavenegar")
		}
	}

	otpCodeTTL := 120 * time.Second
	if v := os.Getenv("AUTH_OTP_CODE_TTL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpCodeTTL = time.Duration(parsed) * time.Second
		}
	}

	otpResendMinInterval := 60 * time.Second
	if v := os.Getenv("AUTH_OTP_RESEND_MIN_INTERVAL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpResendMinInterval = time.Duration(parsed) * time.Second
		}
	}

	otpMaxAttempts := 5
	if v := os.Getenv("AUTH_OTP_MAX_ATTEMPTS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpMaxAttempts = parsed
		}
	}

	otpRequestCapPerWindow := 5
	if v := os.Getenv("AUTH_OTP_REQUEST_CAP_PER_WINDOW"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpRequestCapPerWindow = parsed
		}
	}

	otpRequestCapWindow := 15 * time.Minute
	if v := os.Getenv("AUTH_OTP_REQUEST_CAP_WINDOW_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			otpRequestCapWindow = time.Duration(parsed) * time.Second
		}
	}

	// --- OTP abuse/cost protection limiter (T-05 slice 1) ---
	limiterEnabled := false
	if v := os.Getenv("AUTH_LIMITER_ENABLED"); v != "" {
		limiterEnabled = parseAuthBool(v)
	}

	otpResendCooldownSeconds := parseAuthInt(os.Getenv("AUTH_OTP_RESEND_COOLDOWN_SECONDS"), 60)
	otpMaxSendsPerPhonePerWindow := parseAuthInt(os.Getenv("AUTH_OTP_MAX_SENDS_PER_PHONE_PER_WINDOW"), 5)
	otpMaxSendsPerPhoneWindowSeconds := parseAuthInt(os.Getenv("AUTH_OTP_MAX_SENDS_PER_PHONE_WINDOW_SECONDS"), 900)

	otpLockoutEscalationDurations := parseAuthDurationList(
		os.Getenv("AUTH_OTP_LOCKOUT_ESCALATION_SECONDS"),
		[]time.Duration{15 * time.Minute, time.Hour, 24 * time.Hour},
	)

	otpMaxSendsPerDevicePerHour := parseAuthInt(os.Getenv("AUTH_OTP_MAX_SENDS_PER_DEVICE_PER_HOUR"), 10)
	otpMaxSendsPerIPPerHour := parseAuthInt(os.Getenv("AUTH_OTP_MAX_SENDS_PER_IP_PER_HOUR"), 30)
	otpMaxDistinctPhonesPerIPPerHour := parseAuthInt(os.Getenv("AUTH_OTP_MAX_DISTINCT_PHONES_PER_IP_PER_HOUR"), 10)

	otpGlobalMaxSendsPerHour := parseAuthInt(os.Getenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR"), 1000)
	otpGlobalMaxSendsPerDay := parseAuthInt(os.Getenv("AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY"), 20000)

	otpVerifyMaxFailuresPerPhonePerHour := parseAuthInt(os.Getenv("AUTH_OTP_VERIFY_MAX_FAILURES_PER_PHONE_PER_HOUR"), 10)
	otpVerifyLockDurationSeconds := parseAuthInt(os.Getenv("AUTH_OTP_VERIFY_LOCK_DURATION_SECONDS"), 900)

	trustedProxies := parseAuthCIDRs(os.Getenv("TRUSTED_PROXIES"))
	refreshReuseGraceSeconds := parseAuthInt(os.Getenv("AUTH_REFRESH_REUSE_GRACE_SECONDS"), 10)
	maxActiveSessions := parseAuthInt(os.Getenv("AUTH_MAX_ACTIVE_SESSIONS"), 5)

	// Realtime config (T-14).
	realtimeTicketTTLSeconds := parseAuthInt(os.Getenv("AUTH_REALTIME_TICKET_TTL_SECONDS"), 30)
	realtimeMaxConnectionsPerUser := parseAuthInt(os.Getenv("AUTH_REALTIME_MAX_CONNECTIONS_PER_USER"), 100)
	realtimeHeartbeatInterval := parseAuthInt(os.Getenv("AUTH_REALTIME_HEARTBEAT_INTERVAL_SECONDS"), 15)
	realtimeHeartbeatTimeout := parseAuthInt(os.Getenv("AUTH_REALTIME_HEARTBEAT_TIMEOUT_SECONDS"), 45)

	// Home new-releases window (T-H2).
	homeNewReleasesWindowDays := parseAuthInt(os.Getenv("HOME_NEW_RELEASES_WINDOW_DAYS"), 30)
	homeFeaturedLiveCap := parseAuthInt(os.Getenv("HOME_FEATURED_LIVE_CAP"), 20)
	googleWebClientID := strings.TrimSpace(os.Getenv("GOOGLE_WEB_CLIENT_ID"))

	// AUTH_AUDIT_LOG_ENABLED — default ON (write security events to
	// audit_logs table).
	auditLogEnabled := true
	if v := os.Getenv("AUTH_AUDIT_LOG_ENABLED"); v != "" {
		auditLogEnabled = parseAuthBool(v)
	}

	// Validate: when the limiter is enabled, global maxes must be > 0 so the
	// cost cap is always enforced; TrustedProxies entries are parsed as CIDR
	// above (panic on invalid).
	if limiterEnabled {
		if otpGlobalMaxSendsPerHour <= 0 || otpGlobalMaxSendsPerDay <= 0 {
			panic("AUTH_OTP_GLOBAL_MAX_SENDS_PER_HOUR and AUTH_OTP_GLOBAL_MAX_SENDS_PER_DAY must be > 0 when AUTH_LIMITER_ENABLED=true")
		}
	}

	return AuthConfig{
		JWTAccessSecret:                     jwtAccessSecret,
		JWTRefreshSecret:                    jwtRefreshSecret,
		AccessTTL:                           time.Duration(accessTTL) * time.Minute,
		RefreshTTL:                          time.Duration(refreshTTL) * 24 * time.Hour,
		PasswordLoginEnabled:                passwordLoginEnabled,
		OTPDevMode:                          otpDevMode,
		OTPPepper:                           otpPepper,
		OTPCodeTTL:                          otpCodeTTL,
		OTPResendMinInterval:                otpResendMinInterval,
		OTPMaxAttempts:                      otpMaxAttempts,
		OTPRequestCapPerWindow:              otpRequestCapPerWindow,
		OTPRequestCapWindow:                 otpRequestCapWindow,
		SMSProvider:                         smsProvider,
		KavenegarAPIKey:                     kavenegarAPIKey,
		KavenegarTemplate:                   kavenegarTemplate,
		KavenegarSender:                     kavenegarSender,
		LimiterEnabled:                      limiterEnabled,
		OTPResendCooldownSeconds:            otpResendCooldownSeconds,
		OTPMaxSendsPerPhonePerWindow:        otpMaxSendsPerPhonePerWindow,
		OTPMaxSendsPerPhoneWindowSeconds:    otpMaxSendsPerPhoneWindowSeconds,
		OTPLockoutEscalationDurations:       otpLockoutEscalationDurations,
		OTPMaxSendsPerDevicePerHour:         otpMaxSendsPerDevicePerHour,
		OTPMaxSendsPerIPPerHour:             otpMaxSendsPerIPPerHour,
		OTPMaxDistinctPhonesPerIPPerHour:    otpMaxDistinctPhonesPerIPPerHour,
		OTPGlobalMaxSendsPerHour:            otpGlobalMaxSendsPerHour,
		OTPGlobalMaxSendsPerDay:             otpGlobalMaxSendsPerDay,
		OTPVerifyMaxFailuresPerPhonePerHour: otpVerifyMaxFailuresPerPhonePerHour,
		OTPVerifyLockDurationSeconds:        otpVerifyLockDurationSeconds,
		TrustedProxies:                      trustedProxies,
		RefreshReuseGraceSeconds:            refreshReuseGraceSeconds,
		MaxActiveSessions:                   maxActiveSessions,
		RealtimeTicketTTLSeconds:            realtimeTicketTTLSeconds,
		RealtimeMaxConnectionsPerUser:       realtimeMaxConnectionsPerUser,
		RealtimeHeartbeatInterval:           realtimeHeartbeatInterval,
		RealtimeHeartbeatTimeout:            realtimeHeartbeatTimeout,
		HomeNewReleasesWindowDays:           homeNewReleasesWindowDays,
		HomeFeaturedLiveCap:                 homeFeaturedLiveCap,
		AuditLogEnabled:                     auditLogEnabled,
		GoogleWebClientID:                   googleWebClientID,
	}
}

// parseAuthInt returns the parsed int when v is a valid integer, otherwise def.
// Unlike the existing > 0 convention, zero and negative values are preserved so
// the limiter validation can reject them meaningfully.
func parseAuthInt(v string, def int) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return parsed
}

// parseAuthDurationList parses a comma-separated list of durations in seconds.
// Empty input returns def; any non-positive or non-numeric entry panics.
func parseAuthDurationList(v string, def []time.Duration) []time.Duration {
	if strings.TrimSpace(v) == "" {
		return def
	}
	parts := strings.Split(v, ",")
	out := make([]time.Duration, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		seconds, err := strconv.Atoi(p)
		if err != nil || seconds <= 0 {
			panic(fmt.Sprintf("duration list must be comma-separated positive integers (seconds), got %q", v))
		}
		out = append(out, time.Duration(seconds)*time.Second)
	}
	return out
}

// parseAuthCIDRs parses a comma-separated list of CIDRs. Empty input returns
// nil; any entry that does not parse as a CIDR panics at startup.
func parseAuthCIDRs(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(p); err != nil {
			panic(fmt.Sprintf("TRUSTED_PROXIES entry %q is not a valid CIDR: %v", p, err))
		}
		out = append(out, p)
	}
	return out
}

// parseAuthBool mirrors the convention used by loadFeaturesConfig: only the
// explicit false forms disable the flag; anything else (including empty) leaves
// the caller-provided default untouched.
func parseAuthBool(v string) bool {
	switch v {
	case "false", "FALSE", "0", "no", "NO", "n", "N":
		return false
	}
	return true
}
