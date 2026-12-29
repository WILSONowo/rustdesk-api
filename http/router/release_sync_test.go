package router

import (
	"encoding/json"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/model"
)

func TestSyncAdminOnly(t *testing.T) {
	g, db := stabilityRouter(t)
	if err := db.Model(&model.User{}).Where("id = ?", 1).Update("is_admin", true).Error; err != nil {
		t.Fatal(err)
	}
	for path, method := range map[string]string{"": "GET", "/check": "POST", "/sync": "POST"} {
		for _, token := range []string{"", "member", "pending", "owner"} {
			// Only read status with the admin token. Never trigger a real service in tests.
			if path != "" && token == "owner" {
				continue
			}
			w := request(t, g, method, "/api/admin/release-sync"+path, token, "")
			if token == "pending" && w.Code == 401 {
				continue
			}
			var r struct{ Code int }
			if json.Unmarshal(w.Body.Bytes(), &r) != nil || (r.Code == 0) != (token == "owner") {
				t.Fatalf("%s %s %s", path, token, w.Body.String())
			}
		}
	}
}
