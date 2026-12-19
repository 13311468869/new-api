package router

import (
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

// declareTokenScope declares which access-token scope a dashboard route needs,
// without touching its existing auth middleware (AdminAuth/UserAuth).
// Routes guarded by RequirePermission already declare themselves; every other
// dashboard route must call this, otherwise scoped access tokens get a 403
// ACCESS_TOKEN_ROUTE_UNDECLARED.
func declareTokenScope(group *gin.RouterGroup, method, relativePath, resource, action string) {
	middleware.DeclareAccessTokenPermissionRoute(
		method,
		joinPaths(group.BasePath(), relativePath),
		authz.Permission{Resource: resource, Action: action},
	)
}
