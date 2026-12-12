package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

func userBaseWithMustChange(mustChange bool) *model.UserBase {
	setting := `{"notify_type":"email"}`
	if mustChange {
		setting = `{"must_change_password":true}`
	}
	return &model.UserBase{Id: 1, Username: "gate-user", Status: 1, Role: 1, Setting: setting}
}

func TestAllowMustChangePasswordRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		mustChange bool
		method     string
		path       string
		allowed    bool
	}{
		{name: "无需改密的用户不受影响", mustChange: false, method: http.MethodGet, path: "/api/user/self/groups", allowed: true},
		{name: "强制改密用户可读取自身信息", mustChange: true, method: http.MethodGet, path: "/api/user/self", allowed: true},
		{name: "强制改密用户可提交改密", mustChange: true, method: http.MethodPut, path: "/api/user/self", allowed: true},
		{name: "强制改密用户不可删号", mustChange: true, method: http.MethodDelete, path: "/api/user/self", allowed: false},
		{name: "强制改密用户可获取验证方式", mustChange: true, method: http.MethodGet, path: "/api/verify/methods", allowed: true},
		{name: "强制改密用户可提交验证", mustChange: true, method: http.MethodPost, path: "/api/verify", allowed: true},
		{name: "强制改密用户可刷新令牌", mustChange: true, method: http.MethodPost, path: "/api/user/auth/refresh", allowed: true},
		{name: "强制改密用户不可访问业务接口", mustChange: true, method: http.MethodGet, path: "/api/user/self/groups", allowed: false},
		{name: "强制改密用户不可访问日志接口", mustChange: true, method: http.MethodGet, path: "/api/log/self", allowed: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(testCase.method, testCase.path, nil)

			got := allowMustChangePasswordRequest(c, userBaseWithMustChange(testCase.mustChange))
			if got != testCase.allowed {
				t.Fatalf("allowMustChangePasswordRequest(%s %s) = %v, want %v", testCase.method, testCase.path, got, testCase.allowed)
			}
		})
	}
}
