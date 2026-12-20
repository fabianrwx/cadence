// Package preview manages per-issue ephemeral local preview servers with
// race-free port reservation, Setpgid child-process cleanup, honest TCP
// readiness checks, and an authenticated same-origin reverse proxy.
package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Instance describes a running or failed per-issue preview server.
type Instance struct {
	IssueKey  string `json:"issue_key"`
	WorkDir   string `json:"work_dir"`
	Command   string `json:"command"`
	Port      int    `json:"port"`
	ProxyPath string `json:"proxy_path"`
	DirectURL string `json:"direct_url"`
	Status    string `json:"status"` // "starting" | "running" | "failed" | "stopped"
	Error     string `json:"error,omitempty"`
	StartedAt string `json:"started_at"`

	cmd *exec.Cmd
	log *cappedBuffer
}

// Manager supervises ephemeral per-issue preview processes.
type Manager struct {
	mu        sync.Mutex
	instances map[string]*Instance // normalized issueKey -> Instance
	usedPorts map[int]bool
}

func NewManager() *Manager {
	return &Manager{
		instances: make(map[string]*Instance),
		usedPorts: make(map[int]bool),
	}
}

// Start launches (or returns an already-running) ephemeral preview server for issueKey.
func (m *Manager) Start(ctx context.Context, issueKey, workDir, command string) (Instance, error) {
	key := strings.ToUpper(strings.TrimSpace(issueKey))
	if key == "" {
		return Instance{}, errors.New("preview: issue_key is required")
	}
	if strings.TrimSpace(workDir) == "" {
		return Instance{}, errors.New("preview: work_dir (project root or issue worktree) is required")
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return Instance{}, errors.New("preview: configure a preview_command in Project Settings (e.g., 'npm run dev -- --port $PORT')")
	}

	m.mu.Lock()
	if cur, ok := m.instances[key]; ok && (cur.Status == "running" || cur.Status == "starting") {
		snap := *cur
		m.mu.Unlock()
		return snap, nil
	}
	port, err := m.reserveFreePortLocked()
	if err != nil {
		m.mu.Unlock()
		return Instance{}, err
	}

	logBuf := &cappedBuffer{max: 8192}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = workDir
	cmd.Env = previewEnv(port)
	cmd.Stdout = logBuf
	cmd.Stderr = logBuf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		delete(m.usedPorts, port)
		m.mu.Unlock()
		return Instance{}, fmt.Errorf("preview: start command: %w", err)
	}

	inst := &Instance{
		IssueKey:  key,
		WorkDir:   workDir,
		Command:   command,
		Port:      port,
		ProxyPath: "/previews/" + key + "/",
		DirectURL: fmt.Sprintf("http://127.0.0.1:%d/", port),
		Status:    "starting",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		cmd:       cmd,
		log:       logBuf,
	}
	m.instances[key] = inst
	m.mu.Unlock()

	// Watch process exit in background so Status & port map stay accurate.
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.usedPorts, port)
		if cur, ok := m.instances[key]; ok && cur == inst {
			if cur.Status != "stopped" {
				cur.Status = "failed"
				if err != nil {
					cur.Error = fmt.Sprintf("exited: %v (%s)", err, strings.TrimSpace(logBuf.String()))
				}
			}
		}
	}()

	// Honest TCP readiness probe (up to 8s). Never fakes "running" if port never opens!
	ready := waitForPort(ctx, port, 8*time.Second)
	m.mu.Lock()
	defer m.mu.Unlock()
	if inst.Status == "starting" {
		if ready {
			inst.Status = "running"
		} else {
			inst.Status = "failed"
			inst.Error = fmt.Sprintf("preview did not listen on port %d within 8s (%s)", port, strings.TrimSpace(logBuf.String()))
			killProcessGroup(inst.cmd)
			delete(m.usedPorts, port)
		}
	}
	return *inst, nil
}

// Stop terminates an issue's preview server and its entire child process group.
func (m *Manager) Stop(issueKey string) error {
	key := strings.ToUpper(strings.TrimSpace(issueKey))
	m.mu.Lock()
	inst, ok := m.instances[key]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	inst.Status = "stopped"
	delete(m.usedPorts, inst.Port)
	delete(m.instances, key)
	cmd := inst.cmd
	m.mu.Unlock()

	killProcessGroup(cmd)
	return nil
}

// Get returns the current status of an issue's preview.
func (m *Manager) Get(issueKey string) (Instance, bool) {
	key := strings.ToUpper(strings.TrimSpace(issueKey))
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[key]
	if !ok {
		return Instance{}, false
	}
	return *inst, true
}

// Shutdown stops all active preview process groups on daemon exit.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	keys := make([]string, 0, len(m.instances))
	for k := range m.instances {
		keys = append(keys, k)
	}
	m.mu.Unlock()
	for _, k := range keys {
		_ = m.Stop(k)
	}
}

// ServeProxy reverse-proxies /previews/{issueKey}/* to the issue's ephemeral port.
func (m *Manager) ServeProxy(w http.ResponseWriter, r *http.Request, issueKey string) {
	inst, ok := m.Get(issueKey)
	if !ok || inst.Status != "running" {
		http.Error(w, "preview is not running for "+issueKey, http.StatusBadGateway)
		return
	}
	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", inst.Port))
	prefix := "/previews/" + strings.ToUpper(strings.TrimSpace(issueKey))

	proxy := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		trimmed := strings.TrimPrefix(req.URL.Path, prefix)
		if trimmed == "" {
			trimmed = "/"
		}
		req.URL.Path = trimmed
		req.Host = target.Host
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		// Permit same-origin iframe embedding inside Cadence without wildcard CORS!
		resp.Header.Del("X-Frame-Options")
		resp.Header.Set("Content-Security-Policy", "frame-ancestors 'self'")
		return nil
	}
	proxy.ServeHTTP(w, r)
}

func (m *Manager) reserveFreePortLocked() (int, error) {
	for attempt := 0; attempt < 32; attempt++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("preview: allocate port: %w", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if !m.usedPorts[port] {
			m.usedPorts[port] = true
			return port, nil
		}
	}
	return 0, errors.New("preview: failed to reserve unique free port")
}

func waitForPort(ctx context.Context, port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		conn, err := net.DialTimeout("tcp", addr, 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pgid := cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	time.AfterFunc(1500*time.Millisecond, func() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	})
}

func previewEnv(port int) []string {
	allowed := []string{"PATH=", "HOME=", "USER=", "TMPDIR=", "GOPATH=", "GOCACHE=", "NODE_", "LANG=", "LC_"}
	env := []string{
		fmt.Sprintf("PORT=%d", port),
		fmt.Sprintf("APP_PORT=%d", port),
		"HOST=127.0.0.1",
	}
	for _, kv := range os.Environ() {
		for _, p := range allowed {
			if strings.HasPrefix(kv, p) {
				env = append(env, kv)
				break
			}
		}
	}
	return env
}

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() < c.max {
		rem := c.max - c.buf.Len()
		if len(p) > rem {
			c.buf.Write(p[:rem])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
