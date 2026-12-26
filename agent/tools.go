package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	opensandbox "github.com/alibaba/OpenSandbox/sdks/sandbox/go"
)

// runPython executes python3 code inside a fresh OpenSandbox sandbox
// (python:slim + execd image, see sandbox/Dockerfile) via `python3 -c` and
// returns stdout/stderr/exit code as a JSON string.
func runPython(ctx context.Context, code string) (string, error) {
	image := os.Getenv("SANDBOX_IMAGE")
	if image == "" {
		image = "agent-sandbox-python:dev"
	}
	config := opensandbox.ConnectionConfig{}
	sb, err := opensandbox.CreateSandbox(ctx, config, opensandbox.SandboxCreateOptions{
		Image: image,
	})
	if err != nil {
		return "", fmt.Errorf("create sandbox: %w", err)
	}
	defer func() {
		killCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = sb.Kill(killCtx)
	}()

	execCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	exec, err := sb.RunCommandWithOpts(execCtx, opensandbox.RunCommandRequest{
		Argv: []string{"python3", "-c", code},
	}, nil)
	if err != nil {
		return "", fmt.Errorf("execute code: %w", err)
	}

	var sb2 strings.Builder
	for _, m := range exec.Stdout {
		sb2.WriteString(m.Text)
	}
	stdout := sb2.String()
	sb2.Reset()
	for _, m := range exec.Stderr {
		sb2.WriteString(m.Text)
	}
	stderr := sb2.String()

	out := map[string]any{
		"stdout": stdout,
		"stderr": stderr,
	}
	if exec.ExitCode != nil {
		out["exit_code"] = *exec.ExitCode
	}
	if exec.Error != nil {
		out["error"] = map[string]any{
			"name":  exec.Error.Name,
			"value": exec.Error.Value,
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
