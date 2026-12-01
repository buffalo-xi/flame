package agents

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
)

// The optional ?version=N of the file read endpoints: absent means "the draft", and anything that is not a positive
// integer is refused rather than silently treated as the draft (a typo'd preview must not show the draft as if it were
// v7).
func TestVersionQuery(t *testing.T) {
	cases := []struct {
		raw  string
		want int
		ok   bool
	}{
		{"", 0, true},
		{"3", 3, true},
		{" 4 ", 4, true},
		{"0", 0, false},
		{"-2", 0, false},
		{"v3", 0, false},
		{"3.5", 0, false},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/files?version="+url.QueryEscape(c.raw), nil)

		got, ok := versionQuery(ctx)
		if got != c.want || ok != c.ok {
			t.Errorf("versionQuery(%q) = (%d, %v), want (%d, %v)", c.raw, got, ok, c.want, c.ok)
		}
	}
}
