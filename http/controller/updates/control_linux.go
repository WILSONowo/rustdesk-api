package updates

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type state struct {
	Direct    int    `json:"direct_files"`
	Synced    string `json:"synced"`
	Current   string `json:"current"`
	Available string `json:"available"`
	Checked   int64  `json:"checked"`
	Busy      bool   `json:"busy"`
	Error     string `json:"error"`
}
type controller struct {
	*mirror
	mu    sync.Mutex
	state state
}

func (c *controller) run(syncNow bool) {
	installed := false
	v, assets, err := c.discover()
	current, e := c.current()
	if err == nil {
		err = e
	}
	if err == nil && number(v) < number(current) {
		err = errors.New("已忽略较旧的版本")
	}
	if err == nil && number(v) > number(current) {
		if assets["latest.json"].Name == "" {
			err = errors.New("正式版缺少签名清单")
		} else if syncNow {
			c.direct = 0
			err = c.install(v, assets, "")
			if err == nil {
				installed = true
				current = v
				if c.retain(current) != nil {
					err = errors.New("已更新，旧版本清理失败")
				}
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state = state{Current: current, Available: v, Checked: time.Now().Unix(), Direct: c.state.Direct, Synced: c.state.Synced}
	if installed {
		c.state.Direct = c.direct
		c.state.Synced = current
	}
	if err != nil {
		c.state.Error = err.Error()
	}
}

func (c *controller) status(action string) state {
	c.mu.Lock()
	defer c.mu.Unlock()
	if action != "" && !c.state.Busy {
		c.state.Busy = true
		c.state.Error = ""
		go c.run(action == "sync")
	}
	return c.state
}

// RunMirror is invoked only by the Linux service, never by account API startup.
func RunMirror(root, socket string, args []string) error {
	s, err := newMirror(root)
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	if len(args) == 3 && args[0] == "seed" {
		return s.install(args[1], nil, args[2])
	}
	if len(args) != 1 || args[0] != "serve" {
		return errors.New("usage: revsync serve | seed VERSION DIRECTORY")
	}
	current, err := s.current()
	if err != nil {
		return err
	}
	c := &controller{mirror: s, state: state{Current: current}}
	if st, e := os.Lstat(socket); e == nil && st.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(socket); err != nil {
			return err
		}
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err = os.Chmod(socket, 0660); err != nil {
		return err
	}
	mux := http.NewServeMux()
	for method, action := range map[string]string{"GET /status": "", "POST /check": "check", "POST /sync": "sync"} {
		mux.HandleFunc(method, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(c.status(action))
		})
	}
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	go func() {
		for range tick.C {
			c.status("sync")
		}
	}()
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second}
	return server.Serve(ln)
}
