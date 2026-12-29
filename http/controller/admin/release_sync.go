package admin

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
)

// Actions are constants from the authenticated router. No user-supplied URL,
// file, command or release selector crosses the API boundary.
func ReleaseSync(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", "/run/rev-sync/control.sock")
			},
		}}
		req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, "http://localhost/"+action, nil)
		if err == nil {
			res, e := client.Do(req)
			if e == nil {
				defer res.Body.Close()
				var data json.RawMessage
				if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&data) == nil {
					response.Success(c, data)
					return
				}
			}
		}
		response.Success(c, gin.H{"offline": true})
	}
}
