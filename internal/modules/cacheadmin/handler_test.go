package cacheadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCacheAdminHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("nil redis returns disconnected status and 503 on flush", func(t *testing.T) {
		h := NewHandler(nil)
		r := gin.New()
		r.GET("/status", h.GetStatus)
		r.POST("/flush", h.FlushCache)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		var status CacheStatus
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
		assert.False(t, status.Connected)

		wFlush := httptest.NewRecorder()
		r.ServeHTTP(wFlush, httptest.NewRequest(http.MethodPost, "/flush", nil))
		assert.Equal(t, http.StatusServiceUnavailable, wFlush.Code)
	})

	t.Run("connected redis reports key count and flushes", func(t *testing.T) {
		mr := miniredis.RunT(t)
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })

		require.NoError(t, rdb.Set(context.Background(), "k1", "v1", 0).Err())
		require.NoError(t, rdb.Set(context.Background(), "k2", "v2", 0).Err())

		h := NewHandler(rdb)
		r := gin.New()
		r.GET("/status", h.GetStatus)
		r.POST("/flush", h.FlushCache)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		var status CacheStatus
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
		assert.True(t, status.Connected)
		assert.Equal(t, int64(2), status.KeyCount)

		wFlush := httptest.NewRecorder()
		r.ServeHTTP(wFlush, httptest.NewRequest(http.MethodPost, "/flush", nil))
		assert.Equal(t, http.StatusOK, wFlush.Code)

		n, err := rdb.DBSize(context.Background()).Result()
		require.NoError(t, err)
		assert.Equal(t, int64(0), n)
	})

	t.Run("parseInfoInt extracts values accurately", func(t *testing.T) {
		info := "# Memory\r\nused_memory:1048576\r\nuptime_in_seconds:42\r\n"
		assert.Equal(t, int64(1048576), parseInfoInt(info, "used_memory"))
		assert.Equal(t, int64(42), parseInfoInt(info, "uptime_in_seconds"))
		assert.Equal(t, int64(0), parseInfoInt(info, "missing_key"))
	})
}
