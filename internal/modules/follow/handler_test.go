package follow

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestFollowHandlers_Unauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(nil))

	r := gin.New()
	r.POST("/artists/:id/follow", h.FollowArtist)
	r.DELETE("/artists/:id/follow", h.UnfollowArtist)
	r.POST("/users/:id/follow", h.FollowUser)

	for _, tc := range []struct {
		name   string
		method string
		path   string
	}{
		{name: "follow artist unauthenticated", method: http.MethodPost, path: "/artists/" + uuid.NewString() + "/follow"},
		{name: "unfollow artist unauthenticated", method: http.MethodDelete, path: "/artists/" + uuid.NewString() + "/follow"},
		{name: "follow user unauthenticated", method: http.MethodPost, path: "/users/" + uuid.NewString() + "/follow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
}
