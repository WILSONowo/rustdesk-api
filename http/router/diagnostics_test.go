package router

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	handler "github.com/lejianwen/rustdesk-api/v2/http/controller/diagnostics"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/model"
	diag "github.com/lejianwen/rustdesk-api/v2/service/diagnostics"
	"github.com/sirupsen/logrus"
)

func TestDiagnosticScopeAndPrivacy(t *testing.T) {
	_, accounts := stabilityRouter(t)
	if err := accounts.Model(&model.User{}).Where("id = ?", 1).Update("is_admin", true).Error; err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	global.Logger.SetOutput(&logs)
	global.Logger.SetLevel(logrus.DebugLevel)
	db, err := diag.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := gin.New()
	g.SetTrustedProxies(nil)
	g.Use(middleware.AccountsOrigin(), middleware.Logger())
	handler.Bind(g, db)
	r := diag.Report{Schema: 1, Version: "1.0.0", Trace: strings.Repeat("e", 32), Seq: 1, Duration: 650, Role: "viewer", OS: "android", Arch: "aarch64", State: "failed", Issue: "offline", Capture: "unknown", Encoder: "unknown", Acceleration: "unknown", Codec: "unknown", Initial: "unknown", Route: "unknown", Changes: []diag.Change{}}
	payload, _ := json.Marshal(r)
	path := handler.Endpoint
	for _, test := range []struct {
		body, token string
		want        int
	}{
		{string(payload), "", 204}, {string(payload), "", 204}, {string(payload), "owner", 400},
		{"{}", "", 400}, {strings.Repeat("0", 32769), "", 413},
	} {
		w := request(t, g, "POST", path, test.token, test.body)
		if w.Code != test.want || w.Body.Len() != 0 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(strings.Repeat(" ", 32769)))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 413 {
		t.Fatal("unknown body length", w.Code)
	}
	req = httptest.NewRequest("POST", path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != 415 {
		t.Fatal(w.Code)
	}
	for _, part := range []string{"/overview", "/sessions", "/detail"} {
		method, body := "GET", ""
		if part == "/detail" {
			method = "POST"
			body = `{"trace":"` + r.Trace + `"}`
		}
		for _, token := range []string{"", "member", "pending", "owner"} {
			w := request(t, g, method, handler.Admin+part, token, body)
			if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal("cacheable diagnostics")
			}
			var reply struct {
				Code int             `json:"code"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			if token == "owner" {
				if w.Code != 200 || reply.Code != 0 || len(reply.Data) <= 4 {
					t.Fatal("admin access", w.Body.String())
				}
				if part == "/overview" && !strings.Contains(string(reply.Data), `"attempts":1`) {
					t.Fatal("duplicate reports counted")
				}
				if part != "/overview" && !strings.Contains(string(reply.Data), r.Trace) {
					t.Fatal("missing trace")
				}
			} else if w.Code == 200 && (reply.Code != 403 || len(reply.Data) > 4) {
				t.Fatal("unauthorized access", token)
			}
		}
	}
	for _, s := range []string{"192.0.2.1", r.Trace, "api-token", "/diagnostics", "owner"} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("sensitive field logged")
		}
	}
}
