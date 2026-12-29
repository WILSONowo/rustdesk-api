package updates

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := manifest{Schema: 1, App: "rustdeskrev", Package: "rustdeskrev", Release: "1.0.1", Version: "1.0.1", Key: "rev-ed25519-1", Notes: "<script>test</script>"}
	files := testArtifacts(m.Version)
	write := func(name string, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range files {
		data := []byte(a.File)
		sum := sha256.Sum256(data)
		a.Size = int64(len(data))
		a.SHA256 = hex.EncodeToString(sum[:])
		a.URL = origin + releases + m.Version + "/" + a.File
		write(a.File, data)
		m.Artifacts = append(m.Artifacts, a)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, append([]byte("RustDesk update metadata v1\n"), raw...))
	envelope, err := json.Marshal(map[string]string{"metadata": string(raw), "signature": base64.StdEncoding.EncodeToString(sig)})
	if err != nil {
		t.Fatal(err)
	}
	write("latest.json", envelope)
	g := gin.New()
	if err := bind(g, dir, pub); err != nil {
		t.Fatal(err)
	}
	get := func(path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != code {
			t.Fatalf("%s: got %d", path, w.Code)
		}
		return w.Body.String()
	}
	p := releases + m.Version
	if get(latest, 200) != string(envelope) || strings.Contains(get(p, 200), "<script>") {
		t.Fatal("unsafe release page or unexpected metadata")
	}
	for _, a := range files {
		if get(p+"/"+a.File, 200) != a.File {
			t.Fatal(a.File)
		}
	}
	get(p+"/RustDeskRev-Migration.exe", 404)
	get(p+"/latest.json", 404)
	write(files[0].File, []byte("replaced"))
	get(p+"/"+files[0].File, 503)
	if err := bind(gin.New(), dir, pub); err == nil {
		t.Fatal("changed installer accepted")
	}
	if _, err := parse([]byte(strings.ReplaceAll(string(envelope), "1.0.1", "1.0.2")), pub); err == nil {
		t.Fatal("modified metadata accepted")
	}
}

func TestDisabled(t *testing.T) {
	g := gin.New()
	if err := Register(g, ""); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, latest, nil))
	if w.Code != 204 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code)
	}
}

func testArtifacts(v string) []artifact {
	return []artifact{
		{Platform: "windows", Arch: "x86_64", Format: "exe", File: "RustDeskRev-Setup.exe"},
		{Platform: "windows", Arch: "x86_64", Format: "msi", File: "rustdeskrev-" + v + "-x86_64.msi"},
		{Platform: "windows", Arch: "x86_64", Format: "zip", File: "rustdeskrev-" + v + "-x86_64.zip"},
		{Platform: "linux", Arch: "x86_64", Format: "appimage", File: "rustdeskrev-" + v + "-x86_64.AppImage"},
		{Platform: "linux", Arch: "x86_64", Format: "deb", File: "rustdeskrev-" + v + "-x86_64.deb"},
		{Platform: "linux", Arch: "x86_64", Format: "rpm", File: "rustdeskrev-" + v + "-x86_64.rpm"},
		{Platform: "android", Arch: "aarch64", Format: "apk", File: "rustdeskrev-" + v + "-aarch64-signed.apk"},
	}
}
