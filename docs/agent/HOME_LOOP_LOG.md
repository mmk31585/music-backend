# HOME_LOOP_LOG

2026-12-05 | T-H1 plan: Add discoverable-track contract + TrackCard DTO + batch lookup
Files touched:
- migrations/000074_add_track_published_status.sql (additive: status, published_at, deleted_at + partial index)
- internal/modules/home/model.go (TrackCard, LookupResult, DiscoverableSQL, PlayableBySQL)
- internal/modules/home/dto.go (LookupRequest, LookupResponse, TrackCardResponse)
- internal/modules/home/repository.go (RepositoryInterface, Discoverable/PlayableBy/BatchLookup)
- internal/modules/home/service.go (ServiceInterface, Service)
- internal/modules/home/handler.go (LookupTracksHandler)
- internal/modules/home/routes.go (RegisterRoutes)
- internal/modules/home/repository_test.go (table-driven tests, -race)
- internal/app/container.go (buildHome, HomeService/HomeHandler fields, import)
- internal/app/routes.go (home.RegisterRoutes on /tracks group)
Risks: SQL column name mismatches with TrackCard db tags; playable flag logic must match DiscoverableSQL/PlayableBySQL predicates; batch lookup dedup + order preservation.

2026-12-06 | T-H2 plan: New Releases endpoint with keyset pagination
Files touched:
- internal/common/errors/codes.go (add CodeInvalidCursor = "INVALID_CURSOR")
- internal/config/auth.go (add HomeNewReleasesWindowDays field + loader, env HOME_NEW_RELEASES_WINDOW_DAYS default 30)
- internal/modules/home/model.go (add cursor encode/decode functions: base64 of published_at_unix_micro|id)
- internal/modules/home/repository.go (add NewReleases method to RepositoryInterface + Repository: keyset pagination, no OFFSET, discoverable + optional window_days filter)
- internal/modules/home/service.go (add NewReleases to ServiceInterface + Service)
- internal/modules/home/handler.go (add NewReleasesHandler for GET /tracks/new-releases)
- internal/modules/home/routes.go (register GET /tracks/new-releases)
- internal/modules/home/new_releases_test.go (table-driven tests: ordering, ties across page boundary, limit edge cases, bad cursor, window boundary, empty catalog)
- internal/app/container.go (buildHome wire NewReleases, HomeNewReleasesWindowDays config)
- internal/app/routes.go (home.RegisterRoutes add GET /tracks/new-releases)
Risks: cursor encoding round-trip; keyset WHERE clause must use discoverable predicate + window filter; limit clamping; no OFFSET anywhere; EXPLAIN must show index scan on idx_tracks_discoverable.
Files touched:
- migrations/000074_add_track_published_status.sql (additive: status, published_at, deleted_at + partial index)
- internal/modules/home/model.go (TrackCard, LookupResult, DiscoverableSQL, PlayableBySQL)
- internal/modules/home/dto.go (LookupRequest, LookupResponse, TrackCardResponse)
- internal/modules/home/repository.go (RepositoryInterface, Discoverable/PlayableBy/BatchLookup)
- internal/modules/home/service.go (ServiceInterface, Service)
- internal/modules/home/handler.go (LookupTracksHandler)
- internal/modules/home/routes.go (RegisterRoutes)
- internal/modules/home/repository_test.go (table-driven tests, -race)
- internal/app/container.go (buildHome, HomeService/HomeHandler fields, import)
- internal/app/routes.go (home.RegisterRoutes on /tracks group)
Risks: SQL column name mismatches with TrackCard db tags; playable flag logic must match DiscoverableSQL/PlayableBySQL predicates; batch lookup dedup + order preservation.

2026-12-06 | T-H3 plan: Featured tracks table, public read, admin CRUD
Files touched:
- migrations/000075_create_featured_tracks.sql (additive: featured_tracks table, exclusion constraint on tstzrange for same-track live overlap, CHECK end_at>start_at)
- internal/modules/home/model.go (FeaturedTrack, FeaturedTrackResponse, LivePredSQL, NextBoundary helper)
- internal/modules/home/repository.go (RepositoryInterface + Repository: CreateFeatured, ListFeaturedAdmin, GetFeaturedByID, UpdateFeatured, DeleteFeatured, ListLiveFeaturedForPublic, NextBoundary)
- internal/modules/home/service.go (ServiceInterface + Service: validation rules, business logic, audit + event emission)
- internal/modules/home/handler.go (FeaturedTrackHandler: public GET /tracks/featured; admin POST/GET/PATCH/DELETE under /admin/featured)
- internal/modules/home/routes.go (register public + admin routes)
- internal/modules/home/featured_test.go (table-driven tests: live/scheduled/expired/disabled/soft-deleted matrix; overlap race; authz matrix; validation failures; rune-length limits; update reflects immediately)
- internal/app/container.go (wire FeaturedService/FeaturedHandler, FeaturedFeaturedLimit config, audit recorder, events bus publisher)
- internal/app/routes.go (register public GET /tracks/featured and admin routes)
Risks: exclusion constraint needs btree_gist extension (fallback to advisory lock documented); pagination dedupe by track; Persian rune counting for title/description; authz matrix (guest 401, user 403, admin allowed).
