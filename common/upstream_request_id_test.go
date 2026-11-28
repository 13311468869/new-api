package common

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestCaptureUpstreamRequestIdPrefersNewAPIHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	header := http.Header{}
	header.Set("X-Request-Id", "generic-1")
	header.Set("X-Oneapi-Request-Id", "newapi-1")

	value := CaptureUpstreamRequestId(c, header)
	assert.Equal(t, "newapi-1", value)
	assert.Equal(t, "newapi-1", c.GetString(UpstreamRequestIdKey))
	assert.Equal(t, "X-Oneapi-Request-Id", c.GetString(UpstreamRequestIdSourceKey))
}

func TestCaptureUpstreamRequestIdFallsBackToOtherVendors(t *testing.T) {
	cases := []struct {
		header string
		value  string
	}{
		{"X-Request-Id", "req-1"},
		{"X-Amzn-Request-Id", "amzn-1"},
		{"X-Goog-Request-Id", "goog-1"},
		{"X-Correlation-Id", "corr-1"},
		{"Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"},
		{"cf-ray", "ray-1"},
	}
	for _, tc := range cases {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		header := http.Header{}
		header.Set(tc.header, tc.value)

		assert.Equal(t, tc.value, CaptureUpstreamRequestId(c, header), "header=%s", tc.header)
		assert.Equal(t, tc.value, c.GetString(UpstreamRequestIdKey))
	}
}

func TestCaptureUpstreamRequestIdEmptyWhenNoCandidate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	header := http.Header{}
	header.Set("Content-Type", "application/json")

	assert.Equal(t, "", CaptureUpstreamRequestId(c, header))
	assert.Equal(t, "", c.GetString(UpstreamRequestIdKey))
	assert.Equal(t, "", c.GetString(UpstreamRequestIdSourceKey))
}

func TestCaptureUpstreamRequestIdSkipsBlankValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	header := http.Header{}
	header.Set("X-Oneapi-Request-Id", "   ")
	header.Set("X-Request-Id", "req-2")

	assert.Equal(t, "req-2", CaptureUpstreamRequestId(c, header))
	assert.Equal(t, "X-Request-Id", c.GetString(UpstreamRequestIdSourceKey))
}
