// Package diagnostics provides a write-only public endpoint and administrator
// reports. It does not share the remote-control authentication or audit flow.
package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"hash/maphash"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	diag "github.com/lejianwen/rustdesk-api/v2/service/diagnostics"
)

const Endpoint = "/api/rev/diagnostics/v1"
const Admin = "/api/admin/diagnostics"

type gate struct {
	mu     sync.Mutex
	seed   maphash.Seed
	minute int64
	total  int
	slots  [4096]uint16
}

func (g *gate) allow(ip string, at time.Time) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if addr.Is6() {
		addr = netip.PrefixFrom(addr, 64).Masked().Addr()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// A keyed, fixed-size array of counters. Neither addresses nor IP hashes
	// are retained. The seed and buckets are discarded every minute.
	minute := at.Unix() / 60
	if g.minute != minute || g.total == 0 {
		g.minute = minute
		g.seed = maphash.MakeSeed()
		g.total = 0
		clear(g.slots[:])
	}
	i := maphash.Bytes(g.seed, addr.AsSlice()) % uint64(len(g.slots))
	if g.slots[i] >= 120 || g.total >= 1800 {
		return false
	}
	g.slots[i]++
	g.total++
	return true
}

type Handler struct {
	store    *diag.Store
	limit    gate
	inflight chan struct{}
}

func Bind(g *gin.Engine, store *diag.Store) {
	h := &Handler{store: store, inflight: make(chan struct{}, 12)}
	g.POST(Endpoint, h.receive)
	group := g.Group(Admin, func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Pragma", "no-cache")
		c.Next()
	}, middleware.BackendUserAuth(), middleware.AdminPrivilege())
	group.GET("/overview", h.overview)
	group.GET("/sessions", h.sessions)
	group.POST("/detail", h.detail)
}

func readBody(c *gin.Context, n int64) ([]byte, int) {
	mimeType, _, err := mime.ParseMediaType(c.ContentType())
	if err != nil || mimeType != "application/json" || c.GetHeader("Content-Encoding") != "" {
		return nil, 415
	}
	if c.Request.ContentLength > n {
		return nil, 413
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, n))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			return nil, 413
		}
		return nil, 400
	}
	return body, 0
}

func (h *Handler) receive(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	// Do not let a panic print request headers or data through gin.Recovery.
	defer func() {
		if recover() != nil {
			c.AbortWithStatus(500)
		}
	}()
	if h.store == nil {
		c.Status(503)
		return
	}
	if c.Request.URL.RawQuery != "" || c.GetHeader("Authorization") != "" || c.GetHeader("api-token") != "" || c.GetHeader("Cookie") != "" {
		c.Status(400)
		return
	}
	now := time.Now()
	if !h.limit.allow(c.ClientIP(), now) {
		c.Status(429)
		return
	}
	select {
	case h.inflight <- struct{}{}:
		defer func() { <-h.inflight }()
	default:
		c.Status(429)
		return
	}
	body, status := readBody(c, diag.MaxBody)
	if status != 0 {
		c.Status(status)
		return
	}
	report, err := diag.Parse(body)
	if err != nil {
		c.Status(400)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 1500*time.Millisecond)
	defer cancel()
	err = h.store.Save(ctx, report, now)
	switch {
	case err == nil:
		c.Status(204)
	case errors.Is(err, diag.ErrCapacity), errors.Is(err, diag.ErrBusy):
		c.Status(429)
	case errors.Is(err, diag.ErrInvalid), errors.Is(err, diag.ErrConflict):
		c.Status(400)
	default:
		c.Status(503)
	}
}

func filter(c *gin.Context) diag.Filter {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	return diag.Filter{Days: days, OS: c.Query("os"), Version: c.Query("version")}
}
func finish(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		response.Success(c, data)
	case errors.Is(err, diag.ErrInvalid):
		response.Fail(c, 400, "Invalid query")
	case errors.Is(err, diag.ErrBusy):
		response.Fail(c, 429, "Busy")
	default:
		response.Fail(c, 503, "Diagnostics unavailable")
	}
}
func (h *Handler) overview(c *gin.Context) {
	if h.store == nil {
		response.Fail(c, 503, "Diagnostics disabled")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 7*time.Second)
	defer cancel()
	data, err := h.store.Summary(ctx, filter(c), time.Now())
	finish(c, data, err)
}
func (h *Handler) sessions(c *gin.Context) {
	if h.store == nil {
		response.Fail(c, 503, "Diagnostics disabled")
		return
	}
	before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil {
		finish(c, nil, diag.ErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	data, err := h.store.Sessions(ctx, diag.Query{Filter: filter(c), Before: before, Scope: c.Query("scope"), Mode: c.Query("mode"), Stage: c.Query("stage"), Route: c.Query("route"), Issue: c.Query("issue")}, time.Now())
	finish(c, data, err)
}
func (h *Handler) detail(c *gin.Context) {
	if h.store == nil {
		response.Fail(c, 503, "Diagnostics disabled")
		return
	}
	body, status := readBody(c, 256)
	var req struct {
		Trace string `json:"trace"`
	}
	if status != 0 || json.Unmarshal(body, &req) != nil {
		finish(c, nil, diag.ErrInvalid)
		return
	}
	data, err := h.store.Detail(c.Request.Context(), req.Trace, time.Now())
	if data == nil && err == nil {
		response.Fail(c, 404, "Session not found")
		return
	}
	finish(c, data, err)
}
