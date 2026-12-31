//go:build linux || darwin

package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"restaurant-management-app/internal/testutil"
)

func TestRealBinaryWorkflowAndRestart(t *testing.T) {
	_, dsn := testutil.Postgres(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("Python 3 is required for the private terminal E2E")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binaries := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", binaries+string(os.PathSeparator), "./cmd/server", "./cmd/migrate", "./cmd/admin")
	build.Dir = filepath.Join(root, "backend")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build E2E binaries: %v\n%s", err, output)
	}
	command := exec.CommandContext(ctx, python, filepath.Join(root, "scripts/e2e.py"), "--bin-dir", binaries)
	command.Env = append(os.Environ(), "TEST_DATABASE_URL="+dsn, "PYTHONDONTWRITEBYTECODE=1")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = 5 * time.Second
	t.Cleanup(func() {
		if command.Process != nil {
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
	})
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("real-binary E2E failed: %v\n%s", err, output)
	}
}
