package recommendation

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/mmk31585/music-backend/internal/platform/web"
)

func parseHomeFeedOptions(c *gin.Context) HomeFeedOptions {
	var opts HomeFeedOptions
	refreshRaw := strings.ToLower(strings.TrimSpace(c.Query("refresh")))
	opts.Refresh = refreshRaw == "1" || refreshRaw == "true" || refreshRaw == "yes"
	opts.Seed = strings.TrimSpace(c.Query("seed"))
	if hourRaw := strings.TrimSpace(c.Query("hour")); hourRaw != "" {
		if h, err := strconv.Atoi(hourRaw); err == nil && h >= 0 && h <= 23 {
			opts.Hour = &h
		}
	}
	return opts
}

func (h *Handler) HomeFeed(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	opts := parseHomeFeedOptions(c)
	feed, err := h.homeFeedSvc.BuildFeedWithOptions(c.Request.Context(), userID, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to build home feed"})
		return
	}
	if feed != nil && h.storage != nil {
		ctx := c.Request.Context()
		for i := range feed.Sections {
			h.resolveItems(ctx, feed.Sections[i].Items)
			if feed.Sections[i].SeedTrack != nil {
				tmp := []TrackItem{*feed.Sections[i].SeedTrack}
				h.resolveItems(ctx, tmp)
				feed.Sections[i].SeedTrack = &tmp[0]
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    feed,
	})
}
