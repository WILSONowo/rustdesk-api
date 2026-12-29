package updates

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeGitHub func(*http.Request) (*http.Response, error)

func (f fakeGitHub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReleaseSwitch(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := &mirror{root: t.TempDir(), key: pub, client: &http.Client{}}
	c := controller{mirror: s}
	var files map[string][]byte
	var broken string
	var direct int
	s.client.Transport = fakeGitHub(func(r *http.Request) (*http.Response, error) {
		name := filepath.Base(r.URL.Path)
		data := files[name]
		if name != "latest" {
			if r.URL.Host == "github.com" {
				direct++
			}
			if r.URL.Host == "hub.neko-arc.top" || broken == name {
				data = make([]byte, len(data))
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
	})
	offer := func(v string) {
		m := manifest{Schema: 1, App: "rustdeskrev", Package: "rustdeskrev", Version: v, Release: v, Key: "rev-ed25519-1", Artifacts: testArtifacts(v)}
		files = map[string][]byte{}
		for i := range m.Artifacts {
			a := &m.Artifacts[i]
			files[a.File] = []byte(v + a.File)
			a.Size = int64(len(files[a.File]))
			a.SHA256 = fmt.Sprintf("%x", sha256.Sum256(files[a.File]))
			a.URL = origin + releases + v + "/" + a.File
		}
		meta, _ := json.Marshal(m)
		sig := ed25519.Sign(priv, append([]byte("RustDesk update metadata v1\n"), meta...))
		files["latest.json"], _ = json.Marshal(map[string]string{"metadata": string(meta), "signature": base64.StdEncoding.EncodeToString(sig)})
		rel := release{Tag: "rev-" + v}
		for k, b := range files {
			rel.Assets = append(rel.Assets, asset{Name: k, State: "uploaded", Size: int64(len(b)), URL: githubDownload + rel.Tag + "/" + k})
		}
		files["latest"], _ = json.Marshal(rel)
	}
	check := func(want string, fail bool) {
		t.Helper()
		cur, e := s.current()
		if cur != want || e != nil || (c.state.Error != "") != fail {
			t.Fatal(cur, e, c.state)
		}
		if cur != "" {
			html, err := os.ReadFile(filepath.Join(s.root, "current", "index.html"))
			if err != nil || !strings.Contains(string(html), "RustDeskRev "+cur) {
				t.Fatal(err)
			}
		}
	}
	offer("1.1.9")
	c.run(false)
	check("", false)
	c.run(true)
	check("1.1.9", false)
	if direct != 8 {
		t.Fatal("proxy fallback", direct)
	}
	offer("1.1.10")
	for _, broken = range []string{"latest.json", "RustDeskRev-Setup.exe"} {
		c.run(true)
		check("1.1.9", true)
	}
	broken = ""
	keep := filepath.Join(s.root, "versions", "1.1.9", "other")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.1.10", "1.1.11", "1.1.12", "1.1.13"} {
		offer(v)
		c.run(true)
		check(v, false)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.root, "versions", "1.1.10")); !os.IsNotExist(err) {
		t.Fatal("old release retained")
	}
	offer("1.1.9")
	c.run(true)
	check("1.1.13", true)
}
