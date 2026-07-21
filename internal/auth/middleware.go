package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"go-mongo-demo/internal/model"
)

// RequireAuth reads the "Authorization: Bearer <token>" header, verifies
// the JWT, and stores its claims in the request context (as "user_id" and
// "role") for handlers and downstream middleware (e.g. RequireRole) to
// read.
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing bearer token"})
			return
		}

		claims, err := ParseToken(token)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		}

		c.Set("user_id", claims.UserID)
		c.Set("role", claims.Role)
		c.Next()
	}
}

// RequireRole rejects the request with 403 unless the caller's role (set by
// RequireAuth, so it must run first) is one of the allowed roles. Use this
// to lock down admin-only endpoints.
func RequireRole(allowed ...model.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get("role")
		userRole, _ := role.(model.Role)

		for _, r := range allowed {
			if userRole == r {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "insufficient permissions"})
	}
}
