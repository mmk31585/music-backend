package limiter

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/mmk31585/music-backend/internal/common/phone"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testConfig() LimiterConfig {
	return LimiterConfig{
		Enabled:                  true,
		ResendCooldown:           2 * time.Second,
		MaxSendsPerPhone:         3,
		PerPhoneWindow:           10 * time.Second,
		LockoutEscalation:        []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
		MaxSendsPerDevicePerHour: 2,
		MaxSendsPerIPPerHour:     3,
		MaxDistinctPhonesPerIP:   2,
		GlobalMaxPerHour:         5,
		GlobalMaxPerDay:          100,
		VerifyMaxFailures:        3,
		VerifyLockDuration:       5 * time.Second,
		TrustedProxies:           nil,
	}
}

func mustParseCIDRs(t *testing.T, v string) []*net.IPNet {
	t.Helper()
	out := make([]*net.IPNet, 0)
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		_, cidr, err := net.ParseCIDR(p)
		require.NoError(t, err)
		out = append(out, cidr)
	}
	return out
}

func newTestLimiter(t *testing.T) (Limiter, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	l := New(rdb, nil, testConfig())
	return l, rdb, mr
}

const (
	testPhone   = "+989123456789"
	testPhone2  = "+989912345678"
	testPhone3  = "+989301234567"
	testDevice  = "device-1"
	testDevice2 = "device-2"
	testDevice3 = "device-3"
	testIP      = "1.2.3.4"
	testIP2     = "1.2.3.5"
	testIP3     = "1.2.3.6"
)

func recordSendOK(t *testing.T, l Limiter, phone, device, ip string) {
	t.Helper()
	require.NoError(t, l.RecordSend(context.Background(), phone, device, ip, "register"))
}

func phoneSendCount(t *testing.T, rdb *redis.Client, phone string) int64 {
	t.Helper()
	n, err := rdb.Get(context.Background(), key("phone", "send", phone)).Int64()
	require.NoError(t, err)
	return n
}

func TestLimiter_DisabledIsNoOp(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	cfg := testConfig()
	cfg.Enabled = false
	l := New(rdb, nil, cfg)

	a, err := l.CheckSend(context.Background(), "not-a-phone", testDevice, testIP, "register")
	require.NoError(t, err)
	assert.True(t, a.Allowed, "disabled limiter must allow without validation")

	require.NoError(t, l.RecordSend(context.Background(), "not-a-phone", testDevice, testIP, "register"))
	require.NoError(t, l.RecordVerifyFailure(context.Background(), "not-a-phone"))
	a, err = l.CheckVerifyAllowed(context.Background(), "not-a-phone")
	require.NoError(t, err)
	assert.True(t, a.Allowed)
}

func TestLimiter_InvalidPhoneRejected(t *testing.T) {
	l, _, _ := newTestLimiter(t)

	a, err := l.CheckSend(context.Background(), "not-a-phone", testDevice, testIP, "register")
	require.ErrorIs(t, err, phone.ErrInvalidPhone)
	assert.False(t, a.Allowed)

	err = l.RecordSend(context.Background(), "not-a-phone", testDevice, testIP, "register")
	require.ErrorIs(t, err, phone.ErrInvalidPhone)

	err = l.RecordVerifyFailure(context.Background(), "not-a-phone")
	require.ErrorIs(t, err, phone.ErrInvalidPhone)

	a, err = l.CheckVerifyAllowed(context.Background(), "not-a-phone")
	require.ErrorIs(t, err, phone.ErrInvalidPhone)
	assert.False(t, a.Allowed)
}

func TestLimiter_CooldownBlocksResend(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	recordSendOK(t, l, testPhone, testDevice, testIP)

	a, err := l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "resend cooldown", a.Reason)
	assert.Greater(t, a.RetryAfter, 0*time.Second)
	assert.LessOrEqual(t, a.RetryAfter, 2*time.Second)

	mr.FastForward(3 * time.Second)

	a, err = l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.True(t, a.Allowed, "cooldown must expire")
}

func TestLimiter_PerPhoneCapAndLockout(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		device := testDevice
		if i == 2 {
			device = testDevice2 // avoid device cap (2) interfering with phone cap test
		}
		recordSendOK(t, l, testPhone, device, testIP)
	}
	a, err := l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "per-phone cap exceeded", a.Reason)
	assert.Greater(t, a.RetryAfter, 0*time.Second)
	assert.LessOrEqual(t, a.RetryAfter, 2*time.Second) // escalation[0]

	mr.FastForward(3 * time.Second)
	// Phone window (10s) still holds count==3; second breach -> 5s.
	a, err = l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "per-phone cap exceeded", a.Reason)
	assert.GreaterOrEqual(t, a.RetryAfter, 5*time.Second) // escalation[1]
}

func TestLimiter_LockoutEscalationThirdTier(t *testing.T) {
	// Raise global cap so it doesn't interfere with phone-cap escalation testing.
	cfg := testConfig()
	cfg.GlobalMaxPerHour = 1000
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	l := New(rdb, nil, cfg)
	ctx := context.Background()

	// First breach: fill window, over cap -> 2s lockout.
	for i := 0; i < 3; i++ {
		device := testDevice
		if i == 2 {
			device = testDevice2 // avoid device cap (2) interfering with phone cap test
		}
		recordSendOK(t, l, testPhone, device, testIP)
	}
	a, err := l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.LessOrEqual(t, a.RetryAfter, 2*time.Second)

	mr.FastForward(3 * time.Second) // lockout expired; phone window still holds 3
	a, err = l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.GreaterOrEqual(t, a.RetryAfter, 5*time.Second) // escalation[1]

	mr.FastForward(8 * time.Second) // second lockout + phone window (10s) both expired
	for i := 0; i < 2; i++ {
		device := testDevice2
		if i >= 1 {
			device = testDevice3 // fresh devices; testDevice still at cap from batch 1
		}
		recordSendOK(t, l, testPhone, device, testIP3) // fresh IP; testIP still at cap from batch 1
	}
	a, err = l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.GreaterOrEqual(t, a.RetryAfter, 10*time.Second) // escalation[2] (capped)
}

func TestLimiter_PerDeviceCap(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	recordSendOK(t, l, testPhone, testDevice, testIP)
	recordSendOK(t, l, testPhone2, testDevice, testIP)

	a, err := l.CheckSend(ctx, testPhone2, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "device cap exceeded", a.Reason)

	// Cooldown expired; a different device is not affected by this device's cap.
	mr.FastForward(3 * time.Second)
	a, err = l.CheckSend(ctx, testPhone2, testDevice2, testIP, "register")
	require.NoError(t, err)
	assert.True(t, a.Allowed)
}

func TestLimiter_PerIPCap(t *testing.T) {
	l, _, _ := newTestLimiter(t)
	ctx := context.Background()

	recordSendOK(t, l, testPhone, testDevice, testIP)
	recordSendOK(t, l, testPhone2, testDevice2, testIP)
	recordSendOK(t, l, testPhone, testDevice, testIP) // 3rd from same IP

	a, err := l.CheckSend(ctx, testPhone2, testDevice2, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "ip cap exceeded", a.Reason)
}

func TestLimiter_DistinctPhonesPerIP(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	recordSendOK(t, l, testPhone, testDevice, testIP)
	recordSendOK(t, l, testPhone2, testDevice2, testIP) // 2 distinct phones on IP

	mr.FastForward(3 * time.Second) // expire cooldown
	// Same phone again is already a member; distinct count does not grow.
	a, err := l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.True(t, a.Allowed)

	// A third distinct phone on the same IP is rejected.
	recordSendOK(t, l, testPhone2, testDevice2, testIP2)
	a, err = l.CheckSend(ctx, testPhone3, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "distinct phones per IP cap exceeded", a.Reason)
}

func TestLimiter_SamePhoneTwoIPsSharesPhoneCap(t *testing.T) {
	l, _, _ := newTestLimiter(t)
	ctx := context.Background()

	recordSendOK(t, l, testPhone, testDevice, testIP)  // device=1
	recordSendOK(t, l, testPhone, testDevice, testIP2) // device=2
	recordSendOK(t, l, testPhone, testDevice2, testIP) // device2=1; phone count == 3 across IPs/devices

	a, err := l.CheckSend(ctx, testPhone, testDevice, testIP2, "register")
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "per-phone cap exceeded", a.Reason)
}

func TestLimiter_UniformDenialResponse(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		recordSendOK(t, l, testPhone, "dev-"+fmt.Sprintf("%d", i), fmt.Sprintf("1.2.3.%d", i+1))
	}
	blocked, err := l.CheckSend(ctx, testPhone, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.False(t, blocked.Allowed)
	assert.Equal(t, "per-phone cap exceeded", blocked.Reason)
	assert.Greater(t, blocked.RetryAfter, 0*time.Second)

	mr.FastForward(3 * time.Second)

	// An unknown phone (no counters) is allowed; denial shape is uniform.
	unknown, err := l.CheckSend(ctx, testPhone2, testDevice, testIP, "register")
	require.NoError(t, err)
	assert.True(t, unknown.Allowed)
}

func TestLimiter_VerifyFailureLock(t *testing.T) {
	l, _, mr := newTestLimiter(t)
	ctx := context.Background()

	a, err := l.CheckVerifyAllowed(ctx, testPhone)
	require.NoError(t, err)
	assert.True(t, a.Allowed)

	for i := 0; i < 3; i++ {
		require.NoError(t, l.RecordVerifyFailure(ctx, testPhone))
	}

	a, err = l.CheckVerifyAllowed(ctx, testPhone)
	require.NoError(t, err)
	assert.False(t, a.Allowed)
	assert.Equal(t, "verify locked", a.Reason)
	assert.Greater(t, a.RetryAfter, 0*time.Second)

	mr.FastForward(6 * time.Second)

	a, err = l.CheckVerifyAllowed(ctx, testPhone)
	require.NoError(t, err)
	assert.True(t, a.Allowed, "verify lock must expire")
}

func TestLimiter_GlobalCapTripAndRecover(t *testing.T) {
	// Permissive per-IP/per-device/distinct caps so only the global cap binds.
	cfg := testConfig()
	cfg.MaxSendsPerIPPerHour = 100
	cfg.MaxSendsPerDevicePerHour = 100
	cfg.MaxDistinctPhonesPerIP = 100

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	l := New(rdb, nil, cfg)
	ctx := context.Background()

	phones := []string{testPhone, testPhone2, testPhone3, "+989012345678", "+989211234567"}
	for i, p := range phones {
		ip := fmt.Sprintf("1.2.3.%d", i+10)
		recordSendOK(t, l, p, "dev-"+fmt.Sprintf("%d", i), ip)
	}

	// 6th send trips the global per-hour cap.
	a, err := l.CheckSend(ctx, "+989900000000", testDevice, testIP, "register")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrTemporarilyUnavailable)
	assert.False(t, a.Allowed)

	// After the hour window elapses the cap recovers.
	mr.FastForward(61 * time.Minute)
	a, err = l.CheckSend(ctx, "+989900000000", testDevice, testIP, "register")
	require.NoError(t, err)
	assert.True(t, a.Allowed, "global cap must recover after window")
}

func TestLimiter_ConcurrentNoOverAllowance(t *testing.T) {
	l, rdb, _ := newTestLimiter(t)
	ctx := context.Background()

	const workers = 100
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			_ = l.RecordSend(ctx, testPhone, testDevice, testIP, "register")
		}()
	}
	wg.Wait()

	count := phoneSendCount(t, rdb, testPhone)
	assert.LessOrEqual(t, count, int64(testConfig().MaxSendsPerPhone),
		"phone send counter must never exceed cap under concurrency")
}

func TestIP_TrustedProxyHonorsXFF(t *testing.T) {
	trusted := mustParseCIDRs(t, "127.0.0.0/8")
	assert.Equal(t, "10.0.0.5", ExtractIP("127.0.0.1:54321", "10.0.0.5", trusted))
	assert.Equal(t, "10.0.0.5", ExtractIP("127.0.0.1:54321", "10.0.0.5, 10.0.0.6", trusted))
	assert.Equal(t, "10.0.0.5", ExtractIP("127.0.0.1", "10.0.0.5", trusted)) // no port
}

func TestIP_UntrustedXFFIgnored(t *testing.T) {
	trusted := mustParseCIDRs(t, "127.0.0.0/8")
	assert.Equal(t, "1.2.3.4", ExtractIP("1.2.3.4:8080", "10.0.0.5", trusted))
	assert.Equal(t, "1.2.3.4", ExtractIP("1.2.3.4", "10.0.0.5", trusted))
	assert.Equal(t, "1.2.3.4", ExtractIP("1.2.3.4:8080", "10.0.0.5", nil))
	assert.Equal(t, "", ExtractIP("", "", nil))
}

func TestLimiter_EmptyDeviceIDDoesNotShareBucket(t *testing.T) {
	cfg := testConfig()
	cfg.GlobalMaxPerHour = 100
	cfg.MaxSendsPerDevicePerHour = 2
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	l := New(rdb, nil, cfg)
	ctx := context.Background()

	// 4 distinct users/IPs all omitting deviceId ("") must NOT collapse into a
	// shared "device:send:" bucket of 2/hour.
	phones := []string{testPhone, testPhone2, testPhone3, "+989012345678"}
	for i, p := range phones {
		ip := fmt.Sprintf("10.0.1.%d", i+1)
		a, err := l.CheckSend(ctx, p, "", ip, "login")
		require.NoError(t, err)
		assert.True(t, a.Allowed, "user %d with empty deviceId must not be blocked", i)
		require.NoError(t, l.RecordSend(ctx, p, "", ip, "login"))
	}

	// Verify no "device:send:" key was created in Redis.
	exists, err := rdb.Exists(ctx, key("device", "send", "")).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(0), exists)
}

func TestLimiter_EmptyIPDoesNotShareBucket(t *testing.T) {
	cfg := testConfig()
	cfg.GlobalMaxPerHour = 100
	cfg.MaxSendsPerIPPerHour = 2
	cfg.MaxDistinctPhonesPerIP = 1
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	l := New(rdb, nil, cfg)
	ctx := context.Background()

	phones := []string{testPhone, testPhone2, testPhone3}
	for i, p := range phones {
		dev := fmt.Sprintf("dev-%d", i+1)
		a, err := l.CheckSend(ctx, p, dev, "", "login")
		require.NoError(t, err)
		assert.True(t, a.Allowed, "user %d with empty ip must not be blocked by empty ip bucket", i)
		require.NoError(t, l.RecordSend(ctx, p, dev, "", "login"))
	}

	existsSend, err := rdb.Exists(ctx, key("ip", "send", "")).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(0), existsSend)
	existsDistinct, err := rdb.Exists(ctx, key("ip", "distinct", "")).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(0), existsDistinct)
}
