// Package updates serves a read-only snapshot of a signed RustDeskRev release.
package updates

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const latest = "/api/rev/version/latest"
const releases = "/api/rev/updates/"
const origin = "https://remote.neko-arc.top"
const maxManifest = 64 << 10

//go:embed rev.pub
var publicKey string

//go:embed release.html
var pageHTML string

var stable = regexp.MustCompile(`^(0|[1-9][0-9]{0,2})(\.(0|[1-9][0-9]{0,2})){2}$`)

type artifact struct {
	Platform, Arch, Format, URL, SHA256 string
	File                                string `json:"file_name"`
	Size                                int64
}

type manifest struct {
	Schema              int `json:"schema_version"`
	App, Version, Notes string
	Package             string `json:"package_id"`
	Release             string `json:"release_id"`
	Key                 string `json:"signature_key_id"`
	Artifacts           []artifact
}

func parse(raw []byte, key ed25519.PublicKey) (manifest, error) {
	var envelope struct{ Metadata, Signature string }
	var m manifest
	if len(raw) > maxManifest || json.Unmarshal(raw, &envelope) != nil || len(key) != ed25519.PublicKeySize {
		return m, errors.New("invalid update envelope")
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(envelope.Signature)
	if err != nil || !ed25519.Verify(key, []byte("RustDesk update metadata v1\n"+envelope.Metadata), sig) {
		return m, errors.New("invalid update signature")
	}
	if json.Unmarshal([]byte(envelope.Metadata), &m) != nil || m.App != "rustdeskrev" || m.Package != m.App ||
		m.Schema != 1 || m.Key != "rev-ed25519-1" || m.Release != m.Version || !stable.MatchString(m.Version) {
		return m, errors.New("invalid Rev metadata")
	}
	names := map[string]string{
		"windows/x86_64/exe":    "RustDeskRev-Setup.exe",
		"windows/x86_64/msi":    "rustdeskrev-" + m.Version + "-x86_64.msi",
		"windows/x86_64/zip":    "rustdeskrev-" + m.Version + "-x86_64.zip",
		"android/aarch64/apk":   "rustdeskrev-" + m.Version + "-aarch64-signed.apk",
		"linux/x86_64/deb":      "rustdeskrev-" + m.Version + "-x86_64.deb",
		"linux/x86_64/rpm":      "rustdeskrev-" + m.Version + "-x86_64.rpm",
		"linux/x86_64/appimage": "rustdeskrev-" + m.Version + "-x86_64.AppImage",
	}
	for _, a := range m.Artifacts {
		target := a.Platform + "/" + a.Arch + "/" + a.Format
		if a.File == "" || names[target] != a.File || a.URL != origin+releases+m.Version+"/"+a.File || a.Size <= 0 || a.Size > 1<<30 {
			return m, errors.New("invalid update package")
		}
		delete(names, target)
	}
	if len(names) != 0 {
		return m, errors.New("incomplete Rev release")
	}
	return m, nil
}

func verifyFile(path string, a artifact) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != a.Size {
		return nil, errors.New("invalid file or size")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, io.LimitReader(f, a.Size+1)); err != nil || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 {
		return nil, errors.New("checksum mismatch")
	}
	return st, nil
}

// Register before serving requests. Invalid releases never block account services.
func Register(g *gin.Engine, dir string) error {
	if dir == "" {
		g.GET(latest, func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Status(http.StatusNoContent) })
		return nil
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil {
		return err
	}
	return bind(g, dir, key)
}

func bind(g *gin.Engine, dir string, key ed25519.PublicKey) error {
	f, err := os.Open(filepath.Join(dir, "latest.json"))
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err != nil {
		return err
	}
	m, err := parse(raw, key)
	if err != nil {
		return err
	}
	files := make(map[string]os.FileInfo)
	for _, a := range m.Artifacts {
		st, err := verifyFile(filepath.Join(dir, a.File), a)
		if err != nil {
			return fmt.Errorf("%s: %w", a.File, err)
		}
		files[a.File] = st
	}
	t, err := template.New("release").Parse(pageHTML)
	if err != nil {
		return err
	}
	var page bytes.Buffer
	if err = t.Execute(&page, m); err != nil {
		return err
	}

	g.GET(latest, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Data(http.StatusOK, "application/json", raw)
	})
	path := releases + m.Version
	g.GET(path, func(c *gin.Context) {
		c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
	})
	download := func(c *gin.Context) {
		name := c.Param("file")
		expected, ok := files[name]
		if !ok {
			c.Status(404)
			return
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			c.Status(503)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !os.SameFile(expected, st) || !st.ModTime().Equal(expected.ModTime()) || st.Size() != expected.Size() {
			c.Status(503)
			return
		}
		c.Header("Content-Type", "application/octet-stream")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
		http.ServeContent(c.Writer, c.Request, name, st.ModTime(), f)
	}
	g.GET(path+"/:file", download)
	g.HEAD(path+"/:file", download)
	return nil
}
