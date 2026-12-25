package realtime

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func newTestTicketRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func TestTicketServiceIssueAndConsume(t *testing.T) {
	_, rdb := newTestTicketRedis(t)
	svc := NewTicketService(rdb, 30*time.Second, zap.NewNop())

	ticket, ttl, err := svc.Issue(context.Background(), "user-1", "session-1")
	require.NoError(t, err)
	assert.NotEmpty(t, ticket)
	assert.Equal(t, float64(30), ttl.Seconds())

	userID, sessionID, err := svc.Consume(context.Background(), ticket)
	require.NoError(t, err)
	assert.Equal(t, "user-1", userID)
	assert.Equal(t, "session-1", sessionID)
}

func TestTicketServiceSingleUse(t *testing.T) {
	_, rdb := newTestTicketRedis(t)
	svc := NewTicketService(rdb, 30*time.Second, zap.NewNop())

	ticket, _, err := svc.Issue(context.Background(), "user-1", "session-1")
	require.NoError(t, err)

	// First consume succeeds.
	_, _, err = svc.Consume(context.Background(), ticket)
	require.NoError(t, err)

	// Second consume fails (ticket already deleted).
	_, _, err = svc.Consume(context.Background(), ticket)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid or expired ticket")
}

func TestTicketServiceExpired(t *testing.T) {
	mr, rdb := newTestTicketRedis(t)
	svc := NewTicketService(rdb, 1*time.Second, zap.NewNop())

	ticket, _, err := svc.Issue(context.Background(), "user-1", "session-1")
	require.NoError(t, err)

	mr.FastForward(2 * time.Second)

	_, _, err = svc.Consume(context.Background(), ticket)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid or expired ticket")
}

func TestTicketServiceMalformed(t *testing.T) {
	_, rdb := newTestTicketRedis(t)
	svc := NewTicketService(rdb, 30*time.Second, zap.NewNop())

	// Manually insert a malformed ticket value.
	key := "realtime:ticket:malformed-ticket"
	if err := rdb.Set(context.Background(), key, "just-a-userid", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}

	_, _, consumeErr := svc.Consume(context.Background(), "malformed-ticket")
	assert.Error(t, consumeErr)
	assert.Contains(t, consumeErr.Error(), "invalid ticket payload")
}
