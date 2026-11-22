package enrichment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

type Enricher struct {
	musicBrainz MusicBrainzClient
	lastFM      LastFMClient
	spotify     SpotifyClient
	lrclib      LRCLibClient
	logger      *zap.Logger
}

func NewEnricher(mb MusicBrainzClient, lfm LastFMClient, spot SpotifyClient, lrc LRCLibClient, logger *zap.Logger) *Enricher {
	return &Enricher{
		musicBrainz: mb,
		lastFM:      lfm,
		spotify:     spot,
		lrclib:      lrc,
		logger:      logger,
	}
}

func (e *Enricher) Enrich(ctx context.Context, title, artist, album string, durationSeconds int, scope ...EnrichScope) (*EnrichmentResult, error) {
	query := TrackQuery{
		Title:    title,
		Artist:   artist,
		Album:    album,
		Duration: durationSeconds,
	}

	if query.Title == "" && query.Artist == "" {
		return &EnrichmentResult{Attempted: true}, nil
	}

	// Resolve which sources to run from the scope argument.
	allowed := resolveScope(scope)

	// Respect the caller's context; apply a default overall timeout only if none is set.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}

	type sourceRun struct {
		source Source
		fn     func(ctx context.Context) (interface{}, error)
	}

	runs := []sourceRun{}

	if allowed(SourceMusicBrainz) {
		runs = append(runs, sourceRun{
			source: SourceMusicBrainz,
			fn: func(ctx context.Context) (interface{}, error) {
				return e.musicBrainz.SearchRecording(ctx, query)
			},
		})
	}
	if allowed(SourceLastFM) {
		runs = append(runs, sourceRun{
			source: SourceLastFM,
			fn: func(ctx context.Context) (interface{}, error) {
				return e.lastFM.SearchTrack(ctx, query)
			},
		})
	}
	if allowed(SourceSpotify) {
		runs = append(runs, sourceRun{
			source: SourceSpotify,
			fn: func(ctx context.Context) (interface{}, error) {
				return e.spotify.SearchTrack(ctx, query)
			},
		})
	}
	if allowed(SourceLRCLib) {
		runs = append(runs, sourceRun{
			source: SourceLRCLib,
			fn: func(ctx context.Context) (interface{}, error) {
				return e.lrclib.SearchLyrics(ctx, query)
			},
		})
	}

	// Fan out all enabled sources concurrently, collecting results into a channel.
	type runResult struct {
		source Source
		result interface{}
		err    error
	}

	resultCh := make(chan runResult, len(runs))
	var wg sync.WaitGroup

	for _, r := range runs {
		wg.Add(1)
		go func(sr sourceRun) {
			defer wg.Done()

			res, err := sr.fn(ctx)
			if err != nil {
				resultCh <- runResult{source: sr.source, err: err}
				return
			}
			resultCh <- runResult{source: sr.source, result: res}
		}(r)
	}

	wg.Wait()
	close(resultCh)

	// Collect per-source outcomes.
	var (
		mbResult   *MusicBrainzResult
		lfmResult  *LastFMResult
		spotResult *SpotifyResult
		lrcResult  *LRCLibResult
		sourceResults []SourceResult
	)

	for rr := range resultCh {
		sr := SourceResult{Source: rr.source}
		if rr.err != nil {
			sr.Err = rr.err.Error()
			switch {
			case errors.Is(rr.err, ErrLastFMNotConfigured):
				sr.Status = SourceStatusNotConfigured
			case errors.Is(rr.err, ErrSpotifyNotConfigured):
				sr.Status = SourceStatusNotConfigured
			default:
				sr.Status = SourceStatusFailed
			}
			e.logSourceError(rr.source, rr.err)
		} else {
			sr.Status = SourceStatusSuccess
			sr.Result = rr.result
		}
		sourceResults = append(sourceResults, sr)

		switch rr.source {
		case SourceMusicBrainz:
			if r, ok := rr.result.(*MusicBrainzResult); ok {
				mbResult = r
			}
		case SourceLastFM:
			if r, ok := rr.result.(*LastFMResult); ok {
				lfmResult = r
			}
		case SourceSpotify:
			if r, ok := rr.result.(*SpotifyResult); ok {
				spotResult = r
			}
		case SourceLRCLib:
			if r, ok := rr.result.(*LRCLibResult); ok {
				lrcResult = r
			}
		}
	}

	// Mark sources that were not enabled as skipped.
	allSources := []Source{SourceMusicBrainz, SourceLastFM, SourceSpotify, SourceLRCLib}
	enabled := map[Source]bool{}
	for _, sr := range sourceResults {
		enabled[sr.Source] = true
	}
	for _, s := range allSources {
		if !enabled[s] {
			sourceResults = append(sourceResults, SourceResult{Source: s, Status: SourceStatusSkipped})
		}
	}

	result := MergeResults(mbResult, lfmResult, spotResult, lrcResult)
	result.SourceResults = sourceResults
	return &result, nil
}

// resolveScope determines which sources are enabled based on the variadic scope argument.
// - No scope (or empty) => run all sources.
// - Scope values may be Source constants ("musicbrainz", "lastfm", "spotify", "lrclib")
//   or convenience groups: "all" (all), "lyrics" (lrclib), "cover" (all cover-capable),
//   "artist" (lastfm + spotify).
func resolveScope(scope []EnrichScope) func(Source) bool {
	allowed := map[Source]bool{}

	if len(scope) == 0 || len(scope[0]) == 0 {
		return func(Source) bool { return true }
	}

	for _, s := range scope[0] {
		switch strings.ToLower(string(s)) {
		case "all":
			allowed[SourceMusicBrainz] = true
			allowed[SourceLastFM] = true
			allowed[SourceSpotify] = true
			allowed[SourceLRCLib] = true
		case "lyrics":
			allowed[SourceLRCLib] = true
		case "cover":
			allowed[SourceMusicBrainz] = true
			allowed[SourceLastFM] = true
			allowed[SourceSpotify] = true
			allowed[SourceLRCLib] = true
		case "artist":
			allowed[SourceLastFM] = true
			allowed[SourceSpotify] = true
		default:
			allowed[Source(s)] = true
		}
	}

	return func(s Source) bool { return allowed[s] }
}

func (e *Enricher) logSourceError(source Source, err error) {
	if errors.Is(err, ErrLastFMNotConfigured) {
		e.logger.Debug("last.fm enrichment skipped: not configured")
		return
	}
	if errors.Is(err, ErrSpotifyNotConfigured) {
		e.logger.Debug("spotify enrichment skipped: not configured")
		return
	}
	e.logger.Warn("enrichment source failed",
		zap.String("source", string(source)),
		zap.Error(err),
	)
}

func SerializeResult(result *EnrichmentResult) (string, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("marshal enrichment result: %w", err)
	}
	return string(data), nil
}

func DeserializeResult(raw string) (*EnrichmentResult, error) {
	var result EnrichmentResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, fmt.Errorf("unmarshal enrichment result: %w", err)
	}
	if result.Suggestions == nil {
		result.Suggestions = []EnrichedSuggestion{}
	}
	if result.SourceResults == nil {
		result.SourceResults = []SourceResult{}
	}
	return &result, nil
}
