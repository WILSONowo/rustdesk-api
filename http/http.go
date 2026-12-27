package http

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	diagapi "github.com/lejianwen/rustdesk-api/v2/http/controller/diagnostics"
	"github.com/lejianwen/rustdesk-api/v2/http/controller/updates"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/router"
	"github.com/lejianwen/rustdesk-api/v2/service/diagnostics"
	"github.com/sirupsen/logrus"
	"net/http"
	"os"
	"strings"
)

func ApiInit() {
	gin.SetMode(global.Config.Gin.Mode)
	g := gin.New()
	_ = g.SetTrustedProxies(nil)

	//[WARNING] You trusted all proxies, this is NOT safe. We recommend you to set a value.
	//Please check https://pkg.go.dev/github.com/gin-gonic/gin#readme-don-t-trust-all-proxies for details.
	if global.Config.Gin.TrustProxy != "" {
		pro := strings.Split(global.Config.Gin.TrustProxy, ",")
		err := g.SetTrustedProxies(pro)
		if err != nil {
			panic(err)
		}
	}

	if global.Config.Gin.Mode == gin.ReleaseMode {
		//修改gin Recovery日志 输出为logger的输出点
		if global.Logger != nil {
			gin.DefaultErrorWriter = global.Logger.WriterLevel(logrus.ErrorLevel)
		}
	}
	g.NoRoute(func(c *gin.Context) {
		c.String(http.StatusNotFound, "404 not found")
	})
	g.Use(gin.Recovery())
	if global.Config.Gin.AccountsOrigin {
		g.Use(middleware.AccountsOrigin())
	}
	// Optional telemetry uses its own private database. A damaged or full
	// diagnostics volume must never prevent logins and address-book access.
	var store *diagnostics.Store
	if os.Getenv("REV_DIAGNOSTICS") == "1" {
		var err error
		store, err = diagnostics.Open("./data/rev-diagnostics")
		if err != nil {
			global.Logger.Error("Diagnostics disabled: database unavailable")
		} else {
			ctx, cancel := context.WithCancel(context.Background())
			defer store.Close()
			defer cancel()
			go store.Maintain(ctx, func() { global.Logger.Error("Diagnostics retention task failed") })
		}
	}
	diagapi.Bind(g, store)
	if err := updates.Register(g, os.Getenv("REV_UPDATE_DIR")); err != nil {
		global.Logger.Errorf("Rev update feed disabled: %v", err)
	}
	g.Use(middleware.Logger(), middleware.Limiter())
	router.WebInit(g)
	router.Init(g)
	router.ApiInit(g)
	Run(g, global.Config.Gin.ApiAddr)
}
