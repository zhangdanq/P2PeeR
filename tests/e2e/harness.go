package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const startupTimeout = 10 * time.Second

type Harness struct {
	t          *testing.T
	baseURL    string
	projectDir string
	cmd        *exec.Cmd
	cancel     context.CancelFunc
	waitCh     chan error
	logs       bytes.Buffer
}

type node struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	Status  string `json:"status"`
}

func NewHarness(t *testing.T) *Harness {
	t.Helper()

	projectDir := projectRoot(t)
	binaryPath := buildControlPlaneBinary(t, projectDir)
	addr := reserveAddr(t)
	baseURL := "http://" + addr
	configPath := writeControlPlaneConfig(t, addr)

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(
		ctx,
		binaryPath,
		"-config",
		configPath,
	)
	cmd.Dir = projectDir

	h := &Harness{
		t:          t,
		baseURL:    baseURL,
		projectDir: projectDir,
		cmd:        cmd,
		cancel:     cancel,
		waitCh:     make(chan error, 1),
	}
	cmd.Stdout = &h.logs
	cmd.Stderr = &h.logs

	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start control plane: %v", err)
	}

	go func() {
		h.waitCh <- cmd.Wait()
	}()

	t.Cleanup(h.Close)

	if err := h.waitUntilHealthy(startupTimeout); err != nil {
		t.Fatalf("wait for control plane healthz: %v\nlogs:\n%s", err, h.logs.String())
	}

	return h
}

func (h *Harness) Close() {
	if h.cancel == nil {
		return
	}

	h.cancel()

	select {
	case <-h.waitCh:
	case <-time.After(2 * time.Second):
		if h.cmd != nil && h.cmd.Process != nil {
			_ = h.cmd.Process.Kill()
			<-h.waitCh
		}
	}

	h.cancel = nil
}

func (h *Harness) Healthz() error {
	req, err := http.NewRequest(http.MethodGet, h.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}

	resp, err := h.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected healthz status: %d", resp.StatusCode)
	}

	return nil
}

func (h *Harness) NodeHeartbeat() error {
	body := []byte(`{"id":"node-dev-001","name":"home-node-dev","runtime":"wsl"}`)
	req, err := http.NewRequest(http.MethodPost, h.baseURL+"/v1/nodes/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := h.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("unexpected heartbeat status: %d", resp.StatusCode)
	}

	return nil
}

func (h *Harness) Nodes() ([]node, error) {
	req, err := http.NewRequest(http.MethodGet, h.baseURL+"/v1/nodes", nil)
	if err != nil {
		return nil, err
	}

	resp, err := h.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected nodes status: %d", resp.StatusCode)
	}

	var nodes []node
	if err := json.NewDecoder(resp.Body).Decode(&nodes); err != nil {
		return nil, err
	}

	return nodes, nil
}

func (h *Harness) waitUntilHealthy(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := h.Healthz(); err == nil {
			return nil
		}

		select {
		case err := <-h.waitCh:
			return fmt.Errorf("control plane exited before ready: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}

	return fmt.Errorf("timed out after %s", timeout)
}

func (h *Harness) do(req *http.Request) (*http.Response, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s %s: %w", req.Method, req.URL.String(), err)
	}
	return resp, nil
}

func projectRoot(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve caller path")
	}

	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func reserveAddr(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve tcp addr: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close reserved listener: %v", err)
	}
	return addr
}

func writeControlPlaneConfig(t *testing.T, addr string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "control-plane.test.yaml")
	raw := fmt.Sprintf("http:\n  addr: %q\njwt:\n  secret: %q\n", addr, "dev-secret")

	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write control plane config: %v", err)
	}

	return path
}

func buildControlPlaneBinary(t *testing.T, projectDir string) string {
	t.Helper()

	outputPath := filepath.Join(t.TempDir(), "p2peer-control")
	cmd := exec.Command("go", "build", "-o", outputPath, "./apps/controlplane/cmd/p2peer-control")
	cmd.Dir = projectDir

	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs

	if err := cmd.Run(); err != nil {
		t.Fatalf("build control plane binary: %v\nlogs:\n%s", err, logs.String())
	}

	return outputPath
}
