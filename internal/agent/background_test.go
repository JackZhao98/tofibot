package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/executor"
)

type pendingShell struct {
	executor.Executor
	release chan struct{}
}

func (s pendingShell) Execute(ctx context.Context, _, _, _ string, _ int, _ map[string]string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-s.release:
		return "finished", nil
	}
}

func TestBackgroundShellYieldsAndKeepsTheActualResult(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	m := NewBackgroundTaskManager()
	exec := pendingShell{release: make(chan struct{})}
	wake := make(chan struct{}, 1)
	steer := modelSteering{wake: wake}
	shellCtx, join := steer.toolContext(ctx)
	wake <- struct{}{}
	r := m.RunWithAutoBackground(shellCtx, exec, "", "", "synthetic", 60, nil, nil)
	if !join() || !r.Backgrounded || m.ActiveCount() != 1 || r.TaskID == "" || m.GetResult(r.TaskID) != nil {
		t.Fatalf("did not yield pending command: %+v", r)
	}
	status := WrapExtraBuiltin(buildTaskStatusTool(m))
	if _, err := status.Execute(ctx, map[string]any{"task_id": "missing"}); err == nil {
		t.Fatal("unknown task reported as running")
	}
	waitCtx, finish := steer.toolContext(ctx)
	wake <- struct{}{}
	out, err := status.Execute(waitCtx, map[string]any{"task_id": r.TaskID, "wait": true})
	if !finish() || err != nil || !strings.Contains(out, "pending") {
		t.Fatalf("interrupted wait=%s err=%v", out, err)
	}

	close(exec.release)
	got := m.WaitResult(r.TaskID, time.Second)
	if got == nil || got.Stdout != "finished" || got.ExitCode != 0 || m.CancelTask(r.TaskID) || m.ActiveCount() != 0 {
		t.Fatalf("completed result=%+v, active=%d", got, m.ActiveCount())
	}
	got.Stdout = "changed"
	if again := m.GetResult(r.TaskID); again == nil || again.Stdout != "finished" {
		t.Fatalf("later lookup lost terminal result: %+v", again)
	}
}

func TestBackgroundShellStopDoesNotClaimSuccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	m := NewBackgroundTaskManager()
	wake := make(chan struct{}, 1)
	shellCtx, join := (modelSteering{wake: wake}).toolContext(ctx)
	wake <- struct{}{}
	r := m.RunWithAutoBackground(shellCtx, pendingShell{}, "", "", "synthetic", 60, nil, nil)
	if !join() || !r.Backgrounded {
		t.Fatalf("did not yield: %+v", r)
	}
	out, err := buildTaskStopTool(m).Handler(map[string]any{"task_id": r.TaskID})
	if err != nil || !strings.Contains(out, "requested") || m.CancelTask(r.TaskID) {
		t.Fatalf("stop=%s err=%v", out, err)
	}
	if got := m.WaitResult(r.TaskID, time.Second); got == nil || got.ExitCode == 0 || got.Stderr == "" {
		t.Fatalf("missing executor failure: %+v", got)
	}
}
