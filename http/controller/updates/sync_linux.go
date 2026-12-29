package updates

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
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
	"sort"
	"strings"
	"time"
)

const (
	githubLatest   = "https://api.github.com/repos/WILSONowo/rustdesk/releases/latest"
	githubDownload = "https://github.com/WILSONowo/rustdesk/releases/download/"
	hub            = "https://hub.neko-arc.top/"
	owner          = ".revsync-v1"
)

type asset struct {
	Name, State, Digest string
	Size                int64
	URL                 string `json:"browser_download_url"`
}
type release struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Assets            []asset
}

type mirror struct {
	root   string
	key    ed25519.PublicKey
	client *http.Client
	direct int
}

func newMirror(root string) (*mirror, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid release key")
	}
	return &mirror{root: root, key: key, client: &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) < 6 && r.URL.Scheme == "https" && r.URL.User == nil {
			switch r.URL.Host {
			case "hub.neko-arc.top", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			}
		}
		return errors.New("unexpected download redirect")
	}}}, nil
}

func (s *mirror) get(url string, limit int64, dst io.Writer) error {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RustDeskRev-Sync/1")
	req.Header.Set("Accept-Encoding", "identity")
	client := *s.client
	if limit <= 2<<20 {
		client.Timeout = 30 * time.Second
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > limit {
		return fmt.Errorf("HTTP %d or excessive size", res.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("size limit")
	}
	return nil
}

func (s *mirror) discover() (string, map[string]asset, error) {
	var buf bytes.Buffer
	var r release
	if err := s.get(githubLatest, 2<<20, &buf); err != nil {
		return "", nil, errors.New("GitHub API 请求失败")
	}
	if json.Unmarshal(buf.Bytes(), &r) != nil {
		return "", nil, errors.New("GitHub 响应无效")
	}
	v, ok := strings.CutPrefix(r.Tag, "rev-")
	if !ok || !stable.MatchString(v) || r.Draft || r.Prerelease {
		return "", nil, errors.New("未找到正式版本")
	}
	assets := map[string]asset{}
	for _, a := range r.Assets {
		if _, dup := assets[a.Name]; dup {
			return "", nil, errors.New("附件重复")
		}
		if a.State == "uploaded" && a.URL == githubDownload+r.Tag+"/"+a.Name && a.Size > 0 {
			assets[a.Name] = a
		}
	}
	return v, assets, nil
}

// Download only names validated against the signed manifest. Retry the whole
// file at GitHub even when the proxy returns a corrupt HTTP 200.
func (s *mirror) download(a asset, path string, verify func() error) error {
	if a.Name == "" {
		return errors.New("缺少正式附件")
	}
	for _, prefix := range []string{hub, ""} {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		err = s.get(prefix+a.URL, a.Size, io.MultiWriter(f, h))
		n, seekErr := f.Seek(0, io.SeekCurrent)
		closeErr := f.Close()
		if err == nil && closeErr == nil && seekErr == nil && n == a.Size &&
			(a.Digest == "" || a.Digest == "sha256:"+hex.EncodeToString(h.Sum(nil))) && verify() == nil {
			if prefix == "" {
				s.direct++
			}
			return nil
		}
	}
	return fmt.Errorf("下载或校验失败 %s", a.Name)
}

func number(v string) int {
	var a, b, c int
	fmt.Sscanf(v, "%d.%d.%d", &a, &b, &c)
	return a*1000000 + b*1000 + c
}
func (s *mirror) current() (string, error) {
	dest, err := os.Readlink(filepath.Join(s.root, "current"))
	if os.IsNotExist(err) {
		return "", nil
	}
	v, ok := strings.CutPrefix(dest, "versions/")
	if err != nil || !ok || !stable.MatchString(v) {
		return "", errors.New("当前版本链接无效")
	}
	return v, nil
}
func (s *mirror) readManifest(dir, v string) (manifest, error) {
	path := filepath.Join(dir, "latest.json")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxManifest {
		return manifest{}, errors.New("清单文件无效")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return manifest{}, err
	}
	m, err := parse(raw, s.key)
	if err != nil || m.Version != v {
		return manifest{}, errors.New("清单签名或版本错误")
	}
	return m, nil
}

// A local seed goes through the same checks, without contacting GitHub.
func (s *mirror) install(v string, assets map[string]asset, seed string) error {
	old, err := s.current()
	if err != nil {
		return err
	}
	if !stable.MatchString(v) || number(v) <= number(old) {
		return errors.New("版本必须递增")
	}
	versions := filepath.Join(s.root, "versions")
	if err = os.MkdirAll(versions, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(s.root, ".incoming-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	dir := filepath.Join(stage, v)
	if err = os.Mkdir(dir, 0755); err != nil {
		return err
	}
	fetch := func(name string, size int64, verify func() error) error {
		path := filepath.Join(dir, name)
		if seed != "" {
			src := filepath.Join(seed, name)
			st, e := os.Lstat(src)
			if e != nil || !st.Mode().IsRegular() || st.Size() > size {
				return errors.New("种子文件无效")
			}
			in, e := os.Open(src)
			if e != nil {
				return e
			}
			defer in.Close()
			out, e := os.Create(path)
			if e != nil {
				return e
			}
			_, e = io.Copy(out, io.LimitReader(in, size+1))
			if closeErr := out.Close(); closeErr != nil {
				return closeErr
			}
			if e != nil {
				return e
			}
			return verify()
		}
		a := assets[name]
		if a.Name != name || a.Size > size || (name != "latest.json" && a.Size != size) {
			return fmt.Errorf("附件缺失或大小错误 %s", name)
		}
		return s.download(a, path, verify)
	}
	var m manifest
	if err = fetch("latest.json", maxManifest, func() error {
		var e error
		m, e = s.readManifest(dir, v)
		return e
	}); err != nil {
		return err
	}
	for _, a := range m.Artifacts {
		if err = fetch(a.File, a.Size, func() error { _, e := verifyFile(filepath.Join(dir, a.File), a); return e }); err != nil {
			return err
		}
	}
	t, err := template.New("release").Parse(pageHTML)
	if err != nil {
		return err
	}
	var html bytes.Buffer
	if err = t.Execute(&html, m); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "index.html"), html.Bytes(), 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, owner), []byte(v), 0600); err != nil {
		return err
	}
	next := filepath.Join(stage, "current")
	if err = os.Symlink("versions/"+v, next); err != nil {
		return err
	}
	final := filepath.Join(versions, v)
	if _, err = os.Lstat(final); !os.IsNotExist(err) {
		return errors.New("版本目录已存在，请检查")
	}
	if err = os.Rename(dir, final); err != nil {
		return err
	}
	if err = os.Rename(next, filepath.Join(s.root, "current")); err != nil {
		return errors.Join(err, os.Rename(final, dir))
	}
	return nil
}

// Only prune complete, owned releases. Unexpected files are never traversed.
func (s *mirror) retain(current string) error {
	base := filepath.Join(s.root, "versions")
	dirs, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	sort.Slice(dirs, func(i, j int) bool { return number(dirs[i].Name()) > number(dirs[j].Name()) })
	kept := 1
	for _, entry := range dirs {
		v := entry.Name()
		if !entry.IsDir() || !stable.MatchString(v) || number(v) >= number(current) {
			continue
		}
		dir := filepath.Join(base, v)
		marker := filepath.Join(dir, owner)
		info, e := os.Lstat(marker)
		if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(v)) {
			continue
		}
		data, e := os.ReadFile(marker)
		if e != nil || string(data) != v {
			continue
		}
		m, e := s.readManifest(dir, v)
		if e != nil {
			continue
		}
		kept++
		if kept <= 3 {
			continue
		}
		names := map[string]bool{owner: true, "latest.json": true, "index.html": true}
		for _, a := range m.Artifacts {
			names[a.File] = true
		}
		entries, e := os.ReadDir(dir)
		if e != nil || len(entries) != len(names) {
			continue
		}
		for _, f := range entries {
			if f.Type().IsRegular() {
				delete(names, f.Name())
			}
		}
		if len(names) > 0 {
			continue
		}
		for _, f := range entries {
			if err = os.Remove(filepath.Join(dir, f.Name())); err != nil {
				return err
			}
		}
		if err = os.Remove(dir); err != nil {
			return err
		}
	}
	return nil
}
