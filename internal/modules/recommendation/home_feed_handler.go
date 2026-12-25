package recommendation

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/mmk31585/music-backend/internal/platform/web"
)

func (h *Handler) HomeFeed(c *gin.Context) {
	userID, ok := web.GetUserIDString(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
		return
	}

	feed, err := h.homeFeedSvc.BuildFeed(c.Request.Context(), userID)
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
