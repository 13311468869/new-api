package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
)

func TestShouldCopyUpstreamHeaderSkipsLocalOwnedHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	cases := []struct {
		key  string
		want bool
	}{
		{common.RequestIdKey, false},
		{"x-oneapi-request-id", false},
		{"X-New-Api-Version", false},
		{"x-new-api-version", false},
		{"Msh-Usage-Cache-Write-Tokens-5m", true},
		{"X-Upstream-Request-Id", true},
		{"Content-Length", false},
		{"Transfer-Encoding", false},
	}
	for _, tc := range cases {
		if got := ShouldCopyUpstreamHeader(c, tc.key, []string{"v"}); got != tc.want {
			t.Fatalf("ShouldCopyUpstreamHeader(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestCopyUpstreamHeadersToClientKeepsLocalVersionAndMultiValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Writer.Header().Set("X-New-Api-Version", "v-custom-local")

	upstream := http.Header{}
	upstream["X-New-Api-Version"] = []string{"v1.0.0-rc.48"}
	upstream["X-Oneapi-Request-Id"] = []string{"upstream-req-id"}
	upstream["Msh-Usage-Cache-Write-Tokens-5m"] = []string{"0"}
	upstream["Set-Cookie"] = []string{"a=1", "b=2"}

	CopyUpstreamHeadersToClient(c, upstream)

	if got := w.Header().Get("X-New-Api-Version"); got != "v-custom-local" {
		t.Fatalf("local version header was overwritten: %q", got)
	}
	if got := w.Header().Get("X-Oneapi-Request-Id"); got != "" {
		t.Fatalf("upstream request id should not be copied, got %q", got)
	}
	if got := w.Header().Get("Msh-Usage-Cache-Write-Tokens-5m"); got != "0" {
		t.Fatalf("upstream usage header missing, got %q", got)
	}
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 2 {
		t.Fatalf("multi-value header not preserved: %v", cookies)
	}
}
