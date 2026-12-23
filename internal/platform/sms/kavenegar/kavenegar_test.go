package kavenegar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/mmk31585/music-backend/internal/platform/circuitbreaker"
	"github.com/mmk31585/music-backend/internal/platform/sms"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPhone  = "+989123456789"
	testCode   = "123456"
	testReqID  = "req-123"
	testAPIKey = "secret-key-12345"
	testMasked = "*********6789"
)

// fakeKavenegar is an httptest handler imitating Kavenegar's verify/lookup.
type fakeKavenegar struct {
	mu     sync.Mutex
	hits   int
	status int
	body   string
	queue  []int
	delay  time.Duration
	hang   bool
}

func (f *fakeKavenegar) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits++
	hits := f.hits
	status := f.status
	if len(f.queue) > 0 {
		status = f.queue[0]
		f.queue = f.queue[1:]
	}
	body := f.body
	delay := f.delay
	hang := f.hang
	f.mu.Unlock()

	_ = hits

	if hang {
		// block until the client gives up (context canceled), then return
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Minute):
		}
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (f *fakeKavenegar) Hits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func newServer(t *testing.T, st *fakeKavenegar) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(st.handle))
	t.Cleanup(srv.Close)
	return srv
}

func newProvider(t *testing.T, srv *httptest.Server, breaker *circuitbreaker.Breaker, opts ...func(p *Provider)) *Provider {
	t.Helper()
	p := New(testAPIKey, "verify-template", "10005964", zap.NewNop(), breaker)
	if srv != nil {
		p.baseURL = srv.URL
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

func successBody() string {
	return `{"return":{"status":200,"message":"verification code sent"},"entries":[{"messageid":"msg-1001"}]}`
}

func providerErrorBody(code int, msg string) string {
	return `{"return":{"status":` + strconv.Itoa(code) + `,"message":"` + msg + `"},"entries":[]}`
}

func TestSendOTP_Success_ReturnsSent(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusOK, body: successBody()}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
	assert.Equal(t, "msg-1001", result.ProviderMessageID)
	assert.Equal(t, 1, st.Hits())
}

func TestSendOTP_Success_NumericMessageID(t *testing.T) {
	body := `{"return":{"status":200,"message":"تایید شد"},"entries":[{"messageid":1234567890}]}`
	st := &fakeKavenegar{status: http.StatusOK, body: body}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
	assert.Equal(t, "1234567890", result.ProviderMessageID)
	assert.Equal(t, 1, st.Hits())
}

func TestSendOTP_ProviderErrorCode_Permanent(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusOK, body: providerErrorBody(400, "invalid receptor")}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsPermanent(err), "invalid receptor must be permanent, got %v", err)
	assert.False(t, sms.IsTransient(err))
	assert.False(t, sms.IsUnknown(err))
	assert.Equal(t, sms.SendResult{}, result)
	assert.Equal(t, 1, st.Hits())
}

func TestSendOTP_InsufficientCredit_PermanentNotTransient(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusOK, body: providerErrorBody(401, "insufficient credit")}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsPermanent(err), "insufficient credit must be permanent")
	assert.False(t, sms.IsTransient(err))
}

func TestSendOTP_Server5xx_TransientAndRetries(t *testing.T) {
	st := &fakeKavenegar{queue: []int{http.StatusInternalServerError, http.StatusOK}, body: successBody()}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
	assert.Equal(t, 2, st.Hits(), "first attempt failed (5xx), retry succeeded → 2 hits")
}

func TestSendOTP_AllServerErrors_Transient(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusInternalServerError, body: `{"return":{"status":500,"message":"internal error"}}`}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsTransient(err), "5xx must be transient")
	assert.Equal(t, 2, st.Hits(), "max 1 retry → exactly 2 attempts")
}

func TestSendOTP_NetworkTimeout_Unknown(t *testing.T) {
	st := &fakeKavenegar{hang: true}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := p.SendOTP(ctx, testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsUnknown(err), "client timeout after request sent must be unknown")
	assert.False(t, sms.IsTransient(err))
	assert.False(t, sms.IsPermanent(err))
}

func TestSendOTP_SlowResponse_TimeoutUnknown(t *testing.T) {
	st := &fakeKavenegar{delay: 6 * time.Second, status: http.StatusOK, body: successBody()}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	_, err := p.SendOTP(ctx, testPhone, testCode, testReqID)
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.True(t, sms.IsUnknown(err), "slow response (>5s) must be unknown")
	assert.GreaterOrEqual(t, elapsed, 5*time.Second, "client should wait up to its 5s timeout")
}

func TestSendOTP_MalformedJSON_Permanent(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusOK, body: `{not-json`}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsPermanent(err), "malformed JSON must be permanent")
	assert.False(t, sms.IsTransient(err))
}

func TestSendOTP_Non2xx_Permanent(t *testing.T) {
	st := &fakeKavenegar{status: http.StatusBadRequest, body: "bad request"}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.Error(t, err)
	assert.True(t, sms.IsPermanent(err), "non-2xx non-5xx must be permanent")
	assert.False(t, sms.IsTransient(err))
}

func TestSendOTP_CircuitBreakerOpen_AfterNFailures(t *testing.T) {
	breaker := circuitbreaker.New(circuitbreaker.Config{
		Threshold:    3,
		RecoveryTime: time.Hour, // never recovers during this test
		HalfOpenMax:  1,
	})
	st := &fakeKavenegar{status: http.StatusInternalServerError, body: "err"}
	srv := newServer(t, st)
	p := newProvider(t, srv, breaker)

	for i := 0; i < 3; i++ {
		_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
		require.Error(t, err)
		assert.True(t, sms.IsTransient(err), "call %d should be transient", i+1)
	}

	hitsBefore := st.Hits()
	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.Error(t, err)
	assert.ErrorIs(t, err, circuitbreaker.ErrBreakerOpen)
	assert.Equal(t, hitsBefore, st.Hits(), "breaker open must not call the server")
}

func TestSendOTP_CircuitBreakerHalfOpenRecovers(t *testing.T) {
	breaker := circuitbreaker.New(circuitbreaker.Config{
		Threshold:    1,
		RecoveryTime: 100 * time.Millisecond,
		HalfOpenMax:  1,
	})
	st := &fakeKavenegar{status: http.StatusInternalServerError, body: "err"}
	srv := newServer(t, st)
	p := newProvider(t, srv, breaker)

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.Error(t, err)
	assert.True(t, sms.IsTransient(err))

	_, err = p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.Error(t, err)
	assert.ErrorIs(t, err, circuitbreaker.ErrBreakerOpen)

	time.Sleep(150 * time.Millisecond)
	st.mu.Lock()
	st.status = http.StatusOK
	st.body = successBody()
	st.mu.Unlock()

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)

	result, err = p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
}

func loggedText(logged []observer.LoggedEntry) string {
	var sb strings.Builder
	for _, entry := range logged {
		sb.WriteString(entry.Message)
		sb.WriteString(" ")
		for _, f := range entry.Context {
			sb.WriteString(f.String)
			sb.WriteString(" ")
		}
	}
	return sb.String()
}

func TestSendOTP_NoSecretsInLogs(t *testing.T) {
	core, logged := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	breaker := circuitbreaker.New(circuitbreaker.Config{Threshold: 3})

	st := &fakeKavenegar{status: http.StatusOK, body: successBody()}
	srv := newServer(t, st)
	p := newProvider(t, srv, breaker, func(p *Provider) { p.logger = logger })

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.NoError(t, err)

	text := loggedText(logged.All())
	assert.NotContains(t, text, testAPIKey, "api key must not be logged")
	assert.NotContains(t, text, testPhone, "full phone must not be logged")
	assert.NotContains(t, text, testCode, "code must not be logged")
	assert.Contains(t, text, testMasked, "masked phone (last 4) must be logged")
}

func TestSendOTP_NoSecretsInLogs_OnFailure(t *testing.T) {
	core, logged := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	breaker := circuitbreaker.New(circuitbreaker.Config{Threshold: 3})

	st := &fakeKavenegar{status: http.StatusOK, body: providerErrorBody(400, "invalid receptor")}
	srv := newServer(t, st)
	p := newProvider(t, srv, breaker, func(p *Provider) { p.logger = logger })

	_, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)
	require.Error(t, err)

	text := loggedText(logged.All())
	assert.NotContains(t, text, testAPIKey)
	assert.NotContains(t, text, testPhone)
	assert.NotContains(t, text, testCode)
}

func TestSendOTP_RetryWithJitter(t *testing.T) {
	st := &fakeKavenegar{queue: []int{http.StatusInternalServerError, http.StatusOK}, body: successBody()}
	srv := newServer(t, st)
	p := newProvider(t, srv, circuitbreaker.New(circuitbreaker.Config{Threshold: 3}))

	result, err := p.SendOTP(context.Background(), testPhone, testCode, testReqID)

	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
	assert.Equal(t, 2, st.Hits(), "transient error must be retried exactly once")
}

func TestMaskPhone(t *testing.T) {
	assert.Equal(t, "****", maskPhone("123"))
	assert.Equal(t, "****5678", maskPhone("12345678"))
	assert.Equal(t, testMasked, maskPhone(testPhone))
}
