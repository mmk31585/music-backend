# Authorization Matrix (AUTHZ)

This document inventories every HTTP route in `internal/app/routes.go` and classifies it by
required authentication and ownership rules. It is the reference for T-09 authorization audit.

## Classification scheme

| Class | Meaning |
|-------|---------|
| `Public` | No authentication required. Open to guests. |
| `OptionalAuth` | No authentication required, but an authenticated session may enrich the response. |
| `UserOwned` | Requires auth. Repository query MUST be scoped by `user_id` from the JWT subject, never by an ID taken from the request path/body alone. A user must not be able to access another user's resource via a forged ID (IDOR). |
| `AdminOnly` | Requires auth + admin role (`admin`). |
| `ModeratorOnly` | Requires auth + moderator role. |
| `System` | Infrastructure/health/metrics — no user auth, no data access. |
| `Service-to-service` | Internal endpoints protected by HMAC/shared secret, not user JWT. |

## Expected error responses

| Situation | Status | Error code |
|-----------|--------|------------|
| Guest accesses auth-required route | `401` | `AUTH_REQUIRED` |
| User lacks required role | `403` | `FORBIDDEN` |
| User targets another user's resource | `404` | `NOT_FOUND` (never 403 — avoids leaking existence) |
| Suspended/disabled user with still-valid access token | `401`/`403` | `ACCOUNT_SUSPENDED` / `ACCOUNT_DISABLED` |
| Route not found | `404` | `NOT_FOUND` |

## Route inventory

### System (no auth)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/health` | GET | System | — | `TestHealth` |
| `/api/v1/health/live` | GET | System | — | `TestHealthLive` |
| `/api/v1/health/ready` | GET | System | — | `TestHealthReady` |
| `/api/v1/metrics` | GET | System | — | `TestMetrics` |
| `/api/v1/favicon.ico` | GET | System | — | `TestFavicon` |
| `/api/v1/swagger/*any` | GET | System | — | `TestSwagger` |

### Public media (guest-accessible)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/public/media/cover/:trackID` | GET | Public | — | `TestPublicCover` |
| `/api/v1/public/media/audio/:trackID` | GET | Public | — | `TestPublicAudio` |

### Catalog (public read)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/catalog/artists` | GET | Public | — | `TestCatalogArtists` |
| `/api/v1/catalog/artists/:artistID` | GET | Public | — | `TestCatalogArtist` |
| `/api/v1/catalog/artists/:artistID/*` | GET | Public | — | `TestCatalogArtist*` |
| `/api/v1/catalog/albums` | GET | Public | — | `TestCatalogAlbums` |
| `/api/v1/catalog/albums/:albumID` | GET | Public | — | `TestCatalogAlbum` |
| `/api/v1/catalog/albums/:albumID/*` | GET | Public | — | `TestCatalogAlbum*` |
| `/api/v1/catalog/tracks` | GET | Public | — | `TestCatalogTracks` |
| `/api/v1/catalog/tracks/random` | GET | Public | — | `TestCatalogTrackRandom` |
| `/api/v1/catalog/tracks/:trackId` | GET | Public | — | `TestCatalogTrack` |
| `/api/v1/catalog/tracks/:trackId/credits` | GET | Public | — | `TestCatalogTrackCredits` |
| `/api/v1/catalog/tracks/:trackId/artists` | GET | Public | — | `TestCatalogTrackArtists` |
| `/api/v1/catalog/genres` | GET | Public | — | `TestCatalogGenres` |
| `/api/v1/catalog/genres/:genreID` | GET | Public | — | `TestCatalogGenre` |
| `/api/v1/tracks` | GET | Public | Alias for `/catalog/tracks` | `TestTracksAlias` |
| `/api/v1/tracks/random` | GET | Public | — | `TestTracksRandom` |
| `/api/v1/tracks/:trackId` | GET | Public | — | `TestTracksGet` |
| `/api/v1/tracks/:trackId/credits` | GET | Public | — | `TestTracksCredits` |
| `/api/v1/tracks/:trackId/artists` | GET | Public | — | `TestTracksArtists` |
| `/api/v1/search` | GET | OptionalAuth | — | `TestSearch` |
| `/api/v1/catalog/search` | GET | OptionalAuth | Alias for `/search` | `TestCatalogSearchAlias` |

### Catalog admin (admin-only)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/catalog/artist` | GET/POST | AdminOnly | — | `TestCatalogAdminArtist` |
| `/api/v1/admin/catalog/artist/:artistID` | PATCH/DELETE | AdminOnly | — | `TestCatalogAdminArtist*` |
| `/api/v1/admin/catalog/artist/:artistID/*` | PUT/POST | AdminOnly | — | `TestCatalogAdminArtist*` |
| `/api/v1/admin/catalog/albums` | GET/POST | AdminOnly | — | `TestCatalogAdminAlbums` |
| `/api/v1/admin/catalog/albums/:albumID` | PATCH/DELETE | AdminOnly | — | `TestCatalogAdminAlbum*` |
| `/api/v1/admin/catalog/albums/:albumID/*` | PUT/POST | AdminOnly | — | `TestCatalogAdminAlbum*` |
| `/api/v1/admin/catalog/tracks` | GET/POST | AdminOnly | — | `TestCatalogAdminTracks` |
| `/api/v1/admin/catalog/tracks/:trackId` | PATCH/DELETE | AdminOnly | — | `TestCatalogAdminTrack*` |
| `/api/v1/admin/catalog/tracks/:trackId/*` | PUT/POST | AdminOnly | — | `TestCatalogAdminTrack*` |
| `/api/v1/admin/catalog/genres` | GET/POST | AdminOnly | — | `TestCatalogAdminGenres` |
| `/api/v1/admin/catalog/genres/:genreID` | PATCH/DELETE | AdminOnly | — | `TestCatalogAdminGenre*` |
| `/api/v1/admin/catalog/stats` | GET | AdminOnly | — | `TestCatalogAdminStats` |

### Auth (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/auth/register` | POST | Public | — | `TestAuthRegister` |
| `/api/v1/auth/login` | POST | Public | — | `TestAuthLogin` |
| `/api/v1/auth/forgot-password` | POST | Public | — | `TestAuthForgotPassword` |
| `/api/v1/auth/refresh` | POST | Public | — | `TestAuthRefresh` |
| `/api/v1/auth/logout` | POST | UserOwned | Session owned by JWT subject | `TestAuthLogout` |
| `/api/v1/auth/me` | GET | UserOwned | — | `TestAuthMe` |
| `/api/v1/users/:id/profile` | GET | Public | Public profile (no sensitive data) | `TestAuthPublicProfile` |
| `/api/v1/users/me/profile` | PUT | UserOwned | `user_id` from JWT | `TestAuthUpdateProfile` |
| `/api/v1/users/me/password` | PUT | UserOwned | `user_id` from JWT | `TestAuthChangePassword` |
| `/api/v1/sessions` | GET | UserOwned | Sessions owned by JWT subject | `TestSessionsList` |
| `/api/v1/sessions` | DELETE | UserOwned | All except current | `TestSessionsDeleteAll` |
| `/api/v1/sessions/:id` | DELETE | UserOwned | Must own session ID | `TestSessionsDeleteIDOR` |
| `/api/v1/auth/otp/request` | POST | Public | — | `TestOTPRequest` |
| `/api/v1/auth/otp/verify` | POST | Public | — | `TestOTPVerify` |
| `/api/v1/auth/otp/resend` | POST | Public | — | `TestOTPResend` |
| `/api/v1/auth/phone/link` | POST | UserOwned | Phone linked to JWT subject | `TestAuthLinkPhone` |

### Admin user management

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/users` | GET | AdminOnly | — | `TestAdminListUsers` |
| `/api/v1/admin/users/:id` | GET | AdminOnly | — | `TestAdminGetUser` |
| `/api/v1/admin/users/:id` | PATCH | AdminOnly | Not self, not last admin | `TestAdminUpdateUser` |
| `/api/v1/admin/users/:id` | DELETE | AdminOnly | Not self, not last admin | `TestAdminDeleteUser` |
| `/api/v1/admin/users/:id/status` | PATCH | AdminOnly | Not self, not last admin | `TestAdminUpdateStatus` |
| `/api/v1/admin/users/:id/role` | PATCH | AdminOnly | Not self, not last admin | `TestAdminChangeRole` |
| `/api/v1/admin/audit-logs` | GET | AdminOnly | — | `TestAdminAuditLogs` |

### Playlists (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/playlists` | GET | Public | Public playlists only | `TestPlaylistListPublic` |
| `/api/v1/playlists/:id` | GET | OptionalAuth | Public or owner | `TestPlaylistGet` |
| `/api/v1/playlists` | POST | UserOwned | Owner = JWT subject | `TestPlaylistCreate` |
| `/api/v1/playlists/me` | GET | UserOwned | Owner = JWT subject | `TestPlaylistListMine` |
| `/api/v1/playlists/:id` | PUT/DELETE | UserOwned | Must own playlist | `TestPlaylistUpdateDeleteIDOR` |
| `/api/v1/playlists/:id/collaborative` | PUT | UserOwned | Must own playlist | `TestPlaylistSetCollaborative` |
| `/api/v1/playlists/:id/collaborators` | GET | UserOwned | Must own playlist | `TestPlaylistListCollaborators` |
| `/api/v1/playlists/:id/tracks` | POST/DELETE | UserOwned | Must own playlist | `TestPlaylistTrackAddRemove` |
| `/api/v1/playlists/:id/tracks/reorder` | PUT | UserOwned | Must own playlist | `TestPlaylistReorder` |

### Library (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/library/tracks` | GET | UserOwned | — | `TestLibraryListTracks` |
| `/api/v1/library/tracks/like` | POST | UserOwned | — | `TestLibraryLikeTrack` |
| `/api/v1/library/tracks/:trackId/like` | DELETE | UserOwned | — | `TestLibraryUnlikeTrack` |
| `/api/v1/library/albums` | GET | UserOwned | — | `TestLibraryListAlbums` |
| `/api/v1/library/albums/like` | POST | UserOwned | — | `TestLibraryLikeAlbum` |
| `/api/v1/library/albums/:albumId/like` | DELETE | UserOwned | — | `TestLibraryUnlikeAlbum` |
| `/api/v1/library/artists` | GET | UserOwned | — | `TestLibraryListArtists` |
| `/api/v1/library/artists/follow` | POST | UserOwned | — | `TestLibraryFollowArtist` |
| `/api/v1/library/artists/:artistId/follow` | DELETE | UserOwned | — | `TestLibraryUnfollowArtist` |
| `/api/v1/library/history` | POST/GET | UserOwned | — | `TestLibraryPlayHistory` |
| `/api/v1/library/recently-played` | GET | UserOwned | — | `TestLibraryRecentlyPlayed` |

### History (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/history/record` | POST | UserOwned | — | `TestHistoryRecord` |
| `/api/v1/history` | GET | UserOwned | — | `TestHistoryGet` |
| `/api/v1/history/:id` | DELETE | UserOwned | Must own item | `TestHistoryDeleteIDOR` |
| `/api/v1/history` | DELETE | UserOwned | — | `TestHistoryClear` |

### Sessions (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/sessions` | GET | UserOwned | — | `TestSessionsList` |
| `/api/v1/sessions/:id` | DELETE | UserOwned | Must own session | `TestSessionsDeleteIDOR` |
| `/api/v1/sessions` | DELETE | UserOwned | All except current | `TestSessionsDeleteAll` |

### Queue (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/queue` | GET/DELETE | UserOwned | — | `TestQueue` |
| `/api/v1/queue/tracks` | POST | UserOwned | — | `TestQueueAddTrack` |
| `/api/v1/queue/tracks/:id` | DELETE | UserOwned | — | `TestQueueRemoveTrack` |
| `/api/v1/queue/reorder` | PUT | UserOwned | — | `TestQueueReorder` |

### Follows (user-owned action on target)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/artists/:id/follow` | POST/DELETE | UserOwned | Actor = JWT subject | `TestFollowArtist` |
| `/api/v1/users/:id/follow` | POST/DELETE | UserOwned | Actor = JWT subject | `TestFollowUser` |
| `/api/v1/social/follow/:userId` | POST/DELETE | UserOwned | Actor = JWT subject | `TestSocialFollow` |
| `/api/v1/social/is-following/:userId` | GET | UserOwned | Actor = JWT subject | `TestSocialIsFollowing` |

### Reactions (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/reactions` | POST | UserOwned | — | `TestReactionsReact` |
| `/api/v1/reactions/:targetType/:targetId` | DELETE | UserOwned | — | `TestReactionsRemove` |
| `/api/v1/reactions/:targetType/:targetId/mine` | GET | UserOwned | — | `TestReactionsMine` |
| `/api/v1/reactions/:targetType/:targetId/counts` | GET | Public | — | `TestReactionsCounts` |
| `/api/v1/reactions/tracks` | GET | UserOwned | — | `TestReactionsLikedTracks` |
| `/api/v1/reactions/albums` | GET | UserOwned | — | `TestReactionsLikedAlbums` |

### Notifications (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/notifications` | GET | UserOwned | — | `TestNotificationsList` |
| `/api/v1/notifications/:id/read` | POST | UserOwned | Must own notification | `TestNotificationsReadIDOR` |
| `/api/v1/notifications/read-all` | POST | UserOwned | — | `TestNotificationsReadAll` |

### Subscriptions (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/subscription/plans` | GET | Public | — | `TestSubscriptionPlans` |
| `/api/v1/subscription/me` | GET | UserOwned | — | `TestSubscriptionMe` |
| `/api/v1/subscription/history` | GET | UserOwned | — | `TestSubscriptionHistory` |
| `/api/v1/subscription/checkout` | POST | UserOwned | — | `TestSubscriptionCheckout` |
| `/api/v1/subscription/cancel` | POST | UserOwned | — | `TestSubscriptionCancel` |
| `/api/v1/subscription/payments` | GET | UserOwned | — | `TestSubscriptionPayments` |

### Uploads (user-owned drafts)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/uploads/drafts` | POST | UserOwned | — | `TestUploadsCreateDraft` |
| `/api/v1/uploads/drafts/:draftId/file` | POST | UserOwned | Must own draft | `TestUploadsDraftFileIDOR` |
| `/api/v1/uploads/drafts/mine` | GET | UserOwned | — | `TestUploadsListMyDrafts` |
| `/api/v1/uploads/drafts/:draftId` | GET | UserOwned | Must own draft | `TestUploadsGetDraftIDOR` |
| `/api/v1/uploads/slots` | GET | UserOwned | — | `TestUploadsSlots` |
| `/api/v1/uploads/tracks/:trackId/co-uploaders` | GET | UserOwned | — | `TestUploadsCoUploaders` |
| `/api/v1/uploads/review/*` | GET/POST | ModeratorOnly | — | `TestUploadsReview` |
| `/api/v1/uploads/co-uploaders/*` | POST/DELETE | AdminOnly | — | `TestUploadsCoUploadersAdmin` |

### Social (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/social/parties` | GET | Public | — | `TestSocialParties` |
| `/api/v1/social/parties/:id` | GET | Public | — | `TestSocialParty` |
| `/api/v1/social/rooms` | GET | Public | — | `TestSocialRooms` |
| `/api/v1/social/rooms/:id` | GET | Public | — | `TestSocialRoom` |
| `/api/v1/social/rooms/:id/participants` | GET | Public | — | `TestSocialRoomParticipants` |
| `/api/v1/social/rooms/:id/queue` | GET | Public | — | `TestSocialRoomQueue` |
| `/api/v1/social/clubs` | GET | Public | — | `TestSocialClubs` |
| `/api/v1/social/clubs/:id` | GET | Public | — | `TestSocialClub` |
| `/api/v1/social/clubs/:id/members` | GET | Public | — | `TestSocialClubMembers` |
| `/api/v1/social/clubs/:id/posts` | GET | Public | — | `TestSocialClubPosts` |
| `/api/v1/social/discussions` | GET | Public | — | `TestSocialDiscussions` |
| `/api/v1/social/followers/:userId` | GET | Public | — | `TestSocialFollowers` |
| `/api/v1/social/following/:userId` | GET | Public | — | `TestSocialFollowing` |
| `/api/v1/social/following` | GET | Public | — | `TestSocialFollowingMe` |
| `/api/v1/social/ratings/:trackId` | GET | Public | — | `TestSocialTrackRatings` |
| `/api/v1/social/feed` | GET | UserOwned | — | `TestSocialFeed` |
| `/api/v1/social/follow/:userId` | POST/DELETE | UserOwned | Actor = JWT subject | `TestSocialFollow` |
| `/api/v1/social/parties/*` | POST/PUT | UserOwned | — | `TestSocialParty*` |
| `/api/v1/social/rooms/*` | POST | UserOwned | — | `TestSocialRoom*` |
| `/api/v1/social/clubs/*` | POST | UserOwned | Must own club | `TestSocialClub*` |
| `/api/v1/social/discussions/*` | POST | UserOwned | — | `TestSocialDiscussion*` |
| `/api/v1/social/ratings` | POST | UserOwned | — | `TestSocialCreateRating` |

### Player (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/player/tracks/:id` | GET | OptionalAuth | — | `TestPlayerGetPlaybackTrack` |
| `/api/v1/player/tracks/:id/stream` | GET | OptionalAuth | 302 after authz | `TestPlayerStreamRedirect` |
| `/api/v1/player/tracks/:id/cover` | GET | UserOwned | — | `TestPlayerStreamCover` |
| `/api/v1/admin/player/*` | GET | AdminOnly | — | `TestPlayerAdmin*` |

### Lyrics (public read, admin write)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/tracks/:trackId/lyrics` | GET | Public | — | `TestLyricsGet` |
| `/api/v1/tracks/:trackId/lyrics/all` | GET | Public | — | `TestLyricsGetAll` |
| `/api/v1/admin/lyrics/*` | POST/PUT/DELETE | AdminOnly | — | `TestLyricsAdmin*` |

### Video (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/music-video/:id` | GET | Public | — | `TestVideoGet` |
| `/api/v1/music-video/:id/comments` | GET | Public | — | `TestVideoListComments` |
| `/api/v1/music-videos/explore` | GET | Public | — | `TestVideoExplore` |
| `/api/v1/music-videos/by-track/:trackId` | GET | Public | — | `TestVideoByTrack` |
| `/api/v1/videos` | POST/GET | UserOwned | Owner = JWT subject | `TestVideoUser*` |
| `/api/v1/videos/:id` | DELETE | UserOwned | Must own video | `TestVideoDeleteOwnIDOR` |
| `/api/v1/users/me/music-status` | PUT/DELETE | UserOwned | — | `TestVideoMusicStatus` |
| `/api/v1/users/:id/music-status` | GET | Public | — | `TestVideoMusicStatusPublic` |
| `/api/v1/admin/videos/*` | GET/POST/PUT/DELETE | AdminOnly | — | `TestVideoAdmin*` |

### Creator (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/creator/*` | GET | UserOwned | — | `TestCreator*` |
| `/api/v1/creator/tracks/:trackId` | PUT | UserOwned | Must own track | `TestCreatorUpdateTrackIDOR` |
| `/api/v1/creator/albums/:albumId` | PUT | UserOwned | Must own album | `TestCreatorUpdateAlbumIDOR` |
| `/api/v1/creator/tracks/:trackId` | DELETE | UserOwned | Must own track | `TestCreatorDeleteTrackIDOR` |
| `/api/v1/creator/albums/:albumId` | DELETE | UserOwned | Must own album | `TestCreatorDeleteAlbumIDOR` |

### Reputation (public read)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/reputation/tiers` | GET | Public | — | `TestReputationTiers` |
| `/api/v1/reputation/top` | GET | Public | — | `TestReputationTop` |
| `/api/v1/reputation/users/:userId` | GET | Public | — | `TestReputationUser` |

### Permissions (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/permissions/me` | GET | UserOwned | — | `TestPermissionsMe` |
| `/api/v1/permissions/*` | GET | AdminOnly | — | `TestPermissionsAdmin*` |
| `/api/v1/roles/*` | GET/POST/PUT/DELETE | AdminOnly | — | `TestRolesAdmin*` |
| `/api/v1/users/:id/access/*` | GET/POST | AdminOnly | — | `TestUserAccessAdmin*` |
| `/api/v1/users/:id/roles/*` | POST/DELETE | AdminOnly | — | `TestUserRolesAdmin*` |
| `/api/v1/users/:id/overrides/*` | GET/POST | AdminOnly | — | `TestUserOverridesAdmin*` |

### Subscription admin

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| (none beyond user-owned above) | | | | |

### Ingestion admin

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/ingestion/*` | GET/POST/PATCH/DELETE | AdminOnly | — | `TestIngestionAdmin*` |

### Moderation (moderator)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/moderation/report` | POST | UserOwned | — | `TestModerationReport` |
| `/api/v1/moderation/pending` | GET | ModeratorOnly | — | `TestModerationPending` |
| `/api/v1/moderation/status/:status` | GET | ModeratorOnly | — | `TestModerationByStatus` |
| `/api/v1/moderation/reports/:id` | GET | UserOwned | Must own report | `TestModerationGetReportIDOR` |
| `/api/v1/moderation/resolve/:id` | POST | ModeratorOnly | — | `TestModerationResolve` |
| `/api/v1/moderation/bulk` | POST | ModeratorOnly | — | `TestModerationBulk` |
| `/api/v1/moderation/flag` | POST | UserOwned | — | `TestModerationFlag` |
| `/api/v1/moderation/flags` | GET | UserOwned | — | `TestModerationFlags` |
| `/api/v1/moderation/stats` | GET | ModeratorOnly | — | `TestModerationStats` |
| `/api/v1/moderation/actions` | GET | ModeratorOnly | — | `TestModerationActions` |

### Contribution (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/contributions/leaderboard` | GET | Public | — | `TestContributionsLeaderboard` |
| `/api/v1/contributions` | POST/GET | UserOwned | — | `TestContributions*` |
| `/api/v1/contributions/:id` | GET | UserOwned | Must own contribution | `TestContributionGetIDOR` |
| `/api/v1/contributions/:id/history` | GET | UserOwned | Must own contribution | `TestContributionHistoryIDOR` |
| `/api/v1/contributions/pending` | GET | ModeratorOnly | — | `TestContributionsPending` |
| `/api/v1/contributions/:id/review` | POST | ModeratorOnly | — | `TestContributionReview` |
| `/api/v1/content/:targetType/:targetID/contributions` | GET | UserOwned | — | `TestContributionsByTarget` |
| `/api/v1/content/:targetType/:targetID/versions` | GET | UserOwned | — | `TestContentVersions` |
| `/api/v1/admin/contributions/*` | GET/POST | AdminOnly | — | `TestContributionsAdmin*` |

### Analytics (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/analytics/events` | POST | OptionalAuth | — | `TestAnalyticsEvents` |
| `/api/v1/admin/analytics/overview` | GET | AdminOnly | — | `TestAnalyticsAdminOverview` |

### Notification (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/notifications` | GET/POST | UserOwned | — | `TestNotifications*` |
| `/api/v1/notifications/:id/read` | POST | UserOwned | Must own notification | `TestNotificationsReadIDOR` |
| `/api/v1/notifications/read-all` | POST | UserOwned | — | `TestNotificationsReadAll` |

### Gamification (mixed)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/gamification/*` | GET | UserOwned | — | `TestGamification*` |
| `/api/v1/gamification/badges/check` | POST | UserOwned | — | `TestGamificationCheckBadges` |
| `/api/v1/admin/gamification/xp` | POST | AdminOnly | — | `TestGamificationAdminXP` |

### AI (user-owned)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/ai/*` | GET/POST | UserOwned | — | `TestAI*` |

### Dashboard (public + admin)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/status/maintenance` | GET | Public | — | `TestDashboardMaintenance` |
| `/api/v1/admin/dashboard/stats` | GET | AdminOnly | — | `TestDashboardAdminStats` |
| `/api/v1/admin/dashboard/maintenance` | POST | AdminOnly | — | `TestDashboardAdminMaintenance` |

### Cache admin

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/cache` | GET | AdminOnly | — | `TestCacheAdminStatus` |
| `/api/v1/admin/cache/flush` | POST | AdminOnly | — | `TestCacheAdminFlush` |

### Media admin

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/media` | GET/POST | AdminOnly | — | `TestMediaAdmin*` |
| `/api/v1/admin/media/:id` | DELETE | AdminOnly | — | `TestMediaAdminDelete` |

### Import admin

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/admin/import/*` | GET/POST | AdminOnly | — | `TestImportAdmin*` |

### WS (auth-required ticket)

| Route | Method | Class | Ownership rule | Test name |
|-------|--------|-------|----------------|-----------|
| `/api/v1/ws/ticket` | POST | UserOwned | — | `TestWSTicket` |
| `/api/v1/ws` | GET | UserOwned | Ticket-based | `TestWS` |

## Gaps identified (to fix in T-09)

| Gap | Route | Issue | Action |
|-----|-------|-------|--------|
| Player stream | `/api/v1/player/tracks/:id/stream` | `optionalAuthMW` — stream accessible without auth. Must enforce authz before 302 redirect. | Add auth check in handler before issuing presigned URL. |
| Player stream | `/api/v1/player/tracks/:id/stream` | Presigned URL TTL must be short (default 1h). | Verify TTL config in handler. |
| Playlist public | `/api/v1/playlists/:id` | `optionalAuthMW` — private playlists must not be visible to guests. | Handler must check visibility + ownership. |
| Catalog track | `/api/v1/catalog/tracks/:trackId` | Public read OK (catalog is public). | No change needed. |
| Upload drafts | `/api/v1/uploads/drafts/:draftId` | GET draft — must scope by user_id in repo. | Verify repo query scopes by JWT user_id. |
| Reputation user query | `/api/v1/reputation/users/:userId` | Public query by userId — not user-owned (reputation is public). | No change needed. |

## Next steps

1. Fix any repo queries that scope by request ID instead of JWT user_id for user-owned routes.
2. Standardize error responses: 401 `AUTH_REQUIRED`, 403 `FORBIDDEN`, 404 for foreign resources.
3. Write table-driven authz tests per the "Test name" column above.
4. Verify player stream 302 happens only after authz and TTL is short.
