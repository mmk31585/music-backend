package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/mmk31585/music-backend/internal/platform/sms"
)

// FakeMessage records one outbound OTP send attempt.
type FakeMessage struct {
	Phone             string
	Code              string
	RequestID         string
	ProviderMessageID string
	State             sms.SendState
	SentAt            time.Time
}

// Fake is an in-memory SMS provider for tests and local development.
// It never fails unless Fail is enabled.
type Fake struct {
	mu       sync.Mutex
	messages []FakeMessage
	fail     bool
}

// New returns a Fake provider ready to use.
func New() *Fake { return &Fake{} }

// SetFail enables/disables forced failures on SendOTP.
func (f *Fake) SetFail(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = fail
}

// SendOTP appends the message to memory and returns a Sent result.
// It never fails unless Fail is enabled.
func (f *Fake) SendOTP(_ context.Context, phone, code, requestID string) (sms.SendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.fail {
		return sms.SendResult{}, sms.ErrPermanent(fmt.Errorf("fake provider: delivery disabled"))
	}

	msg := FakeMessage{
		Phone:             phone,
		Code:              code,
		RequestID:         requestID,
		ProviderMessageID: fmt.Sprintf("fake-%d", len(f.messages)+1),
		State:             sms.SendStateSent,
		SentAt:            time.Now(),
	}
	f.messages = append(f.messages, msg)

	return sms.SendResult{
		ProviderMessageID: msg.ProviderMessageID,
		State:             msg.State,
	}, nil
}

// LastCode returns the code and request ID of the most recent send to phone.
// TEST-ONLY accessor; only meaningful in AUTH_OTP_DEV_MODE. Not an HTTP endpoint.
func (f *Fake) LastCode(phone string) (code, requestID string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i := len(f.messages) - 1; i >= 0; i-- {
		if f.messages[i].Phone == phone {
			return f.messages[i].Code, f.messages[i].RequestID, true
		}
	}
	return "", "", false
}

// Messages returns a copy of all recorded messages.
func (f *Fake) Messages() []FakeMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]FakeMessage, len(f.messages))
	copy(out, f.messages)
	return out
}

// Clear removes all recorded messages for test isolation.
func (f *Fake) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = nil
}
