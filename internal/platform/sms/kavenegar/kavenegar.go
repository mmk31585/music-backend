package kavenegar

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/mmk31585/music-backend/internal/platform/circuitbreaker"
	"github.com/mmk31585/music-backend/internal/platform/sms"
)

const (
	defaultBaseURL = "https://api.kavenegar.com/v1"
	clientTimeout  = 5 * time.Second
	maxRetries     = 1
	minJitter      = 50 * time.Millisecond
	maxJitter      = 150 * time.Millisecond
)

// Provider sends OTPs via the Kavenegar template-based verify/lookup API.
type Provider struct {
	baseURL  string
	apiKey   string
	template string
	sender   string
	logger   *zap.Logger
	client   *http.Client
	breaker  *circuitbreaker.Breaker
}

// New returns a Kavenegar provider backed by a 5-second HTTP client, a
// circuit breaker, and at most one jittered retry on transient failures.
func New(apiKey, template, sender string, logger *zap.Logger, breaker *circuitbreaker.Breaker) *Provider {
	if logger == nil {
		logger = zap.NewNop()
	}
	if breaker == nil {
		breaker = circuitbreaker.New(circuitbreaker.Config{
			Threshold:    3,
			RecoveryTime: 30 * time.Second,
			HalfOpenMax:  1,
		})
	}
	return &Provider{
		baseURL:  defaultBaseURL,
		apiKey:   apiKey,
		template: template,
		sender:   sender,
		logger:   logger,
		client:   &http.Client{Timeout: clientTimeout},
		breaker:  breaker,
	}
}

// SendOTP delivers an OTP via Kavenegar's verify/lookup endpoint.
func (p *Provider) SendOTP(ctx context.Context, phone, code, requestID string) (sms.SendResult, error) {
	p.logger.Info("kavenegar send attempt",
		zap.String("phone", maskPhone(phone)),
		zap.String("request_id", requestID),
	)

	var result sms.SendResult
	err := p.breaker.Call(ctx, func(ctx context.Context) error {
		var err error
		result, err = p.sendWithRetry(ctx, phone, code, requestID)
		return err
	})
	if err != nil {
		p.logger.Warn("kavenegar send failed",
			zap.String("phone", maskPhone(phone)),
			zap.String("request_id", requestID),
			zap.Error(err),
		)
		return sms.SendResult{}, err
	}
	p.logger.Info("kavenegar send succeeded",
		zap.String("phone", maskPhone(phone)),
		zap.String("request_id", requestID),
		zap.String("message_id", result.ProviderMessageID),
	)
	return result, nil
}

func (p *Provider) sendWithRetry(ctx context.Context, phone, code, requestID string) (sms.SendResult, error) {
	result, err := p.sendOnce(ctx, phone, code, requestID)
	if err == nil || !sms.IsTransient(err) {
		return result, err
	}

	delay := minJitter + time.Duration(rand.Int64N(int64(maxJitter-minJitter)/int64(time.Millisecond)))*time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return sms.SendResult{}, sms.ErrUnknown(ctx.Err())
	case <-timer.C:
	}
	return p.sendOnce(ctx, phone, code, requestID)
}

func (p *Provider) sendOnce(ctx context.Context, phone, code, requestID string) (sms.SendResult, error) {
	u, err := url.Parse(p.baseURL + "/" + p.apiKey + "/verify/lookup.json")
	if err != nil {
		return sms.SendResult{}, sms.ErrPermanent(err)
	}
	q := u.Query()
	q.Set("receptor", phone)
	q.Set("template", p.template)
	q.Set("token", code)
	if p.sender != "" {
		q.Set("sender", p.sender)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return sms.SendResult{}, sms.ErrPermanent(err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return sms.SendResult{}, p.classifyTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return sms.SendResult{}, sms.ErrUnknown(err)
	}

	switch {
	case resp.StatusCode == http.StatusOK:
		return p.parseSuccess(body)
	case resp.StatusCode >= 500:
		return sms.SendResult{}, sms.ErrTransient(errors.New("kavenegar: server error " + resp.Status))
	default:
		return sms.SendResult{}, sms.ErrPermanent(errors.New("kavenegar: unexpected status " + resp.Status))
	}
}

func (p *Provider) parseSuccess(body []byte) (sms.SendResult, error) {
	var parsed kavenegarResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return sms.SendResult{}, sms.ErrPermanent(err)
	}
	if parsed.Return.Status == http.StatusOK {
		msgID := ""
		if len(parsed.Entries) > 0 {
			msgID = string(parsed.Entries[0].MessageID)
		}
		return sms.SendResult{ProviderMessageID: msgID, State: sms.SendStateSent}, nil
	}
	return sms.SendResult{}, sms.ErrPermanent(errors.New("kavenegar: " + parsed.Return.Message))
}

func (p *Provider) classifyTransportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return sms.ErrUnknown(err)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if errors.Is(urlErr.Err, context.DeadlineExceeded) {
			return sms.ErrUnknown(urlErr)
		}
		var netErr *net.OpError
		if errors.As(urlErr.Err, &netErr) && netErr.Timeout() {
			return sms.ErrTransient(urlErr)
		}
		return sms.ErrTransient(urlErr)
	}
	return sms.ErrTransient(err)
}

type kavenegarResponse struct {
	Return  kavenegarReturn  `json:"return"`
	Entries []kavenegarEntry `json:"entries"`
}

type kavenegarReturn struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

type kavenegarEntry struct {
	MessageID flexString `json:"messageid"`
}

// flexString accepts both JSON strings ("msg-1001") and JSON numbers (123456789),
// because Kavenegar's real API returns messageid as an integer.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		*f = flexString(str)
		return nil
	}
	*f = flexString(s)
	return nil
}

// maskPhone returns phone with all but the last 4 digits replaced by *.
func maskPhone(phone string) string {
	if len(phone) <= 4 {
		return "****"
	}
	return strings.Repeat("*", len(phone)-4) + phone[len(phone)-4:]
}

var _ sms.Provider = (*Provider)(nil)
