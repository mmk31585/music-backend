package player

import (
	"context"
	"time"
)

const playEventTimeout = 5 * time.Second

func (s *Service) DispatchPlayStarted(
	userID string,
	track *PlaybackTrack,
	duration int,
	completed bool,
	source string,
) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), playEventTimeout)
		defer cancel()
		s.TrackPlayed(
			ctx,
			userID,
			track,
			duration,
			completed,
			source,
		)
	}()
}
