package common

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePagination(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		query  string
		limit  int
		offset int
	}{
		{"", 20, 0},
		{"limit=10&offset=5", 10, 5},
		{"limit=0&offset=-3", 20, 0},
		{"limit=500&offset=2", 100, 2},
		{"limit=abc&offset=xyz", 20, 0},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?"+tc.query, nil)
		p := ParsePagination(c)
		assert.Equal(t, tc.limit, p.Limit, tc.query)
		assert.Equal(t, tc.offset, p.Offset, tc.query)
	}
}

func TestParseUUID(t *testing.T) {
	id := uuid.New()
	got, err := ParseUUID(id.String())
	require.NoError(t, err)
	assert.Equal(t, id, got)

	_, err = ParseUUID("not-a-uuid")
	assert.ErrorIs(t, err, ErrInvalidInput)
}

func TestSlugify_PersianAndLatin(t *testing.T) {
	assert.Equal(t, "hello-world", Slugify("Hello, World!"))
	assert.NotEmpty(t, Slugify("شب انتظار"))
	assert.NotEmpty(t, Slugify("چهارگاه و همایون"))
	assert.NotEmpty(t, Slugify("   "))
}
