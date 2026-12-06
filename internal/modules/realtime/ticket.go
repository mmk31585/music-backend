package realtime

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// TicketService issues and consumes single-use WS tickets stored in Redis.
// Tickets are bound to a session ID and have a short TTL (default 30s).
type TicketService struct {
	rdb *redis.Client
	ttl time.Duration
	log *zap.Logger
}

func NewTicketService(rdb *redis.Client, ttl time.Duration, log *zap.Logger) *TicketService {
	return &TicketService{rdb: rdb, ttl: ttl, log: log}
}

// Issue creates a single-use WS ticket bound to the given session.
// Returns the ticket string and its TTL duration.
func (s *TicketService) Issue(ctx context.Context, userID, sessionID string) (string, time.Duration, error) {
	ticket := uuid.NewString()
	key := fmt.Sprintf("realtime:ticket:%s", ticket)
	value := fmt.Sprintf("%s|%s", userID, sessionID)

	if err := s.rdb.Set(ctx, key, value, s.ttl).Err(); err != nil {
		s.log.Error("realtime ticket: failed to store ticket",
			zap.String("user_id", userID), zap.Error(err))
		return "", 0, err
	}
	return ticket, s.ttl, nil
}

// Consume atomically consumes a ticket (GETDEL) and returns the bound userID and sessionID.
// Returns an error if the ticket is missing, expired, or malformed.
func (s *TicketService) Consume(ctx context.Context, ticket string) (userID, sessionID string, err error) {
	key := fmt.Sprintf("realtime:ticket:%s", ticket)
	value, err := s.rdb.GetDel(ctx, key).Result()
	if err != nil {
		if err == redis.Nil {
			return "", "", fmt.Errorf("invalid or expired ticket")
		}
		return "", "", err
	}

	parts := splitTicketValue(value)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid ticket payload")
	}
	return parts[0], parts[1], nil
}

// splitTicketValue splits "userID|sessionID" into two parts.
func splitTicketValue(value string) []string {
	for i := 0; i < len(value); i++ {
		if value[i] == '|' {
			return []string{value[:i], value[i+1:]}
		}
	}
	return []string{value}
}
