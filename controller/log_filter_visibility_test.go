package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// 普通用户既看不到上游请求 ID，也不能拿它当检索条件（否则可当探测通道）。
func TestLogFilterHidesUpstreamRequestIdForNonAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/log/self?upstream_request_id=secret-upstream&username=someone&channel=7", nil)

	userFilter := logFilterFromQuery(c, false)
	assert.Empty(t, userFilter.UpstreamRequestId, "普通用户的上游请求 ID 过滤必须被忽略")
	assert.Empty(t, userFilter.Username, "普通用户不能按用户名过滤")
	assert.Zero(t, userFilter.Channel, "普通用户不能按渠道过滤")

	adminFilter := logFilterFromQuery(c, true)
	assert.Equal(t, "secret-upstream", adminFilter.UpstreamRequestId, "管理员应能按上游请求 ID 检索")
	assert.Equal(t, "someone", adminFilter.Username)
	assert.Equal(t, 7, adminFilter.Channel)
}
