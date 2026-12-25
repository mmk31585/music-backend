package permissions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

type stubPermService struct {
	ServiceInterface
	allow bool
}

func (s *stubPermService) HasPermission(_ context.Context, _, _ string) (bool, error) {
	return s.allow, nil
}

func (s *stubPermService) HasAnyPermission(_ context.Context, _ string, _ ...string) (bool, error) {
	return s.allow, nil
}

func (s *stubPermService) ResolveUserAccess(_ context.Context, _ string) (UserAccess, error) {
	return UserAccess{}, nil
}

func TestPermissionsMiddleware_NoPanicOnMissingUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &stubPermService{allow: true}

	t.Run("RequirePermission returns 401 when auth_user_id absent", func(t *testing.T) {
		r := gin.New()
		r.GET("/x", RequirePermission(svc, "upload_track"), func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("RequireAnyPermission returns 401 when auth_user_id absent", func(t *testing.T) {
		r := gin.New()
		r.GET("/x", RequireAnyPermission(svc, "upload_track"), func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("InjectUserAccess passes through when auth_user_id absent", func(t *testing.T) {
		r := gin.New()
		r.GET("/x", InjectUserAccess(svc), func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("RequirePermission denies with 403 when disallowed", func(t *testing.T) {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("auth_user_id", "u-1")
			c.Next()
		})
		r.GET("/x", RequirePermission(&stubPermService{allow: false}, "upload_track"), func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}
