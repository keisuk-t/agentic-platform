package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	opensandbox "github.com/alibaba/OpenSandbox/sdks/sandbox/go"
)

const maxCodeBytes = 128*1024 - 1

func (s *session) runPython(ctx context.Context, code string) (string, error) {
	if len(code) > maxCodeBytes {
		return "", errors.New("Python code exceeds 131071 bytes. Split it across run_python calls and save intermediate data in files")
	}
	if err := s.ensureSandbox(ctx); err != nil {
		return "", fmt.Errorf("create sandbox: %w", err)
	}
	execCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	exec, err := s.sandbox.RunCommandWithOpts(execCtx, opensandbox.RunCommandRequest{
		Argv:    []string{"python3", "-c", code},
		Timeout: (5 * time.Minute).Milliseconds(),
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
