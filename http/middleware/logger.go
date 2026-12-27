package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/sirupsen/logrus"
	"strings"
)

// Logger 日志中间件
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Includes unsupported methods and malformed requests to these paths.
		if strings.HasPrefix(c.Request.URL.Path, "/api/rev/diagnostics") || strings.HasPrefix(c.Request.URL.Path, "/api/admin/diagnostics") {
			c.Next()
			return
		}
		global.Logger.WithFields(
			logrus.Fields{
				"uri":    c.Request.URL,
				"ip":     c.ClientIP(),
				"method": c.Request.Method,
			}).Debug("Request")
		c.Next()
	}
}
