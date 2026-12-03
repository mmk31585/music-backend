package fake

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/mmk31585/music-backend/internal/platform/sms"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFake_SendOTP_RecordsMessage(t *testing.T) {
	f := New()
	ctx := context.Background()

	result, err := f.SendOTP(ctx, "+989123456789", "123456", "req-1")

	require.NoError(t, err)
	assert.Equal(t, sms.SendStateSent, result.State)
	assert.NotEmpty(t, result.ProviderMessageID)

	msgs := f.Messages()
	require.Len(t, msgs, 1)
	assert.Equal(t, "+989123456789", msgs[0].Phone)
	assert.Equal(t, "123456", msgs[0].Code)
	assert.Equal(t, "req-1", msgs[0].RequestID)
	assert.Equal(t, result.ProviderMessageID, msgs[0].ProviderMessageID)
	assert.Equal(t, sms.SendStateSent, msgs[0].State)
	assert.NotZero(t, msgs[0].SentAt)
}

func TestFake_SendOTP_MultiplePhones_LastCode(t *testing.T) {
	f := New()
	ctx := context.Background()

	_, err := f.SendOTP(ctx, "+989123456789", "code-a", "req-a")
	require.NoError(t, err)
	_, err = f.SendOTP(ctx, "+989123456789", "code-b", "req-b")
	require.NoError(t, err)
	_, err = f.SendOTP(ctx, "+989123456788", "code-c", "req-c")
	require.NoError(t, err)

	code, requestID, ok := f.LastCode("+989123456789")
	require.True(t, ok)
	assert.Equal(t, "code-b", code)
	assert.Equal(t, "req-b", requestID)

	code, requestID, ok = f.LastCode("+989123456788")
	require.True(t, ok)
	assert.Equal(t, "code-c", code)
	assert.Equal(t, "req-c", requestID)

	_, _, ok = f.LastCode("+989123456777")
	assert.False(t, ok)
}

func TestFake_Messages_ReturnsCopy(t *testing.T) {
	f := New()
	ctx := context.Background()

	_, err := f.SendOTP(ctx, "+989123456789", "123456", "req-1")
	require.NoError(t, err)

	msgs := f.Messages()
	require.Len(t, msgs, 1)

	// Mutating the returned slice must not affect the internal store.
	msgs[0].Code = "tampered"
	msgs = append(msgs, FakeMessage{})

	again := f.Messages()
	require.Len(t, again, 1)
	assert.Equal(t, "123456", again[0].Code)
}

func TestFake_Clear(t *testing.T) {
	f := New()
	ctx := context.Background()

	_, err := f.SendOTP(ctx, "+989123456789", "123456", "req-1")
	require.NoError(t, err)
	assert.Len(t, f.Messages(), 1)

	f.Clear()
	assert.Empty(t, f.Messages())

	_, _, ok := f.LastCode("+989123456789")
	assert.False(t, ok)

	// Must still work after Clear.
	_, err = f.SendOTP(ctx, "+989123456789", "999999", "req-2")
	require.NoError(t, err)
	assert.Len(t, f.Messages(), 1)
}

func TestFake_SetFail(t *testing.T) {
	f := New()
	f.SetFail(true)
	ctx := context.Background()

	_, err := f.SendOTP(ctx, "+989123456789", "123456", "req-1")
	require.Error(t, err)
	assert.True(t, sms.IsPermanent(err))
	assert.Empty(t, f.Messages())
}

func TestFake_ConcurrentSendOTP(t *testing.T) {
	f := New()
	ctx := context.Background()

	const n = 200
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			phone := fmt.Sprintf("+98912345%03d", i)
			_, err := f.SendOTP(ctx, phone, fmt.Sprintf("code-%d", i), fmt.Sprintf("req-%d", i))
			assert.NoError(t, err)
		}(i)
	}
	wg.Wait()

	msgs := f.Messages()
	assert.Len(t, msgs, n)
	seen := make(map[string]bool, n)
	for _, m := range msgs {
		assert.NotEmpty(t, m.ProviderMessageID)
		assert.Equal(t, sms.SendStateSent, m.State)
		seen[m.RequestID] = true
	}
	assert.Len(t, seen, n)
}
