package sms

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSendStateConstants(t *testing.T) {
	assert.Equal(t, SendState("queued"), SendStateQueued)
	assert.Equal(t, SendState("sent"), SendStateSent)
	assert.Equal(t, SendState("failed"), SendStateFailed)
	assert.Equal(t, SendState("unknown"), SendStateUnknown)
	assert.NotEqual(t, SendStateSent, SendStateFailed)
	assert.NotEqual(t, SendStateSent, SendStateUnknown)
}

func TestSendResult(t *testing.T) {
	r := SendResult{ProviderMessageID: "msg-1", State: SendStateSent}
	assert.Equal(t, "msg-1", r.ProviderMessageID)
	assert.Equal(t, SendStateSent, r.State)
	assert.True(t, r.State == SendStateSent)
}

func TestErrorClassification(t *testing.T) {
	underlying := errors.New("boom")

	tests := []struct {
		name      string
		err       error
		isT       bool
		isP       bool
		isU       bool
		unwrapsTo error
	}{
		{"transient", ErrTransient(underlying), true, false, false, underlying},
		{"permanent", ErrPermanent(underlying), false, true, false, underlying},
		{"unknown", ErrUnknown(underlying), false, false, true, underlying},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, errors.Is(tt.err, tt.unwrapsTo), "should unwrap to underlying error")
			assert.Equal(t, tt.isT, IsTransient(tt.err))
			assert.Equal(t, tt.isP, IsPermanent(tt.err))
			assert.Equal(t, tt.isU, IsUnknown(tt.err))
			assert.Contains(t, tt.err.Error(), tt.unwrapsTo.Error())
		})
	}
}

func TestErrorClassification_NonSmsError(t *testing.T) {
	assert.False(t, IsTransient(errors.New("plain error")))
	assert.False(t, IsPermanent(errors.New("plain error")))
	assert.False(t, IsUnknown(errors.New("plain error")))
	assert.False(t, IsTransient(nil))
	assert.False(t, IsPermanent(nil))
	assert.False(t, IsUnknown(nil))
}

func TestErrorChain_IsTransientNested(t *testing.T) {
	inner := errors.New("inner")
	wrapped := fmt.Errorf("outer: %w", ErrTransient(inner))

	require.True(t, IsTransient(wrapped))
	require.False(t, IsPermanent(wrapped))
	require.False(t, IsUnknown(wrapped))
	require.ErrorIs(t, wrapped, inner)
}
