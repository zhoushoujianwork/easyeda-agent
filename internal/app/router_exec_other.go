//go:build !windows

package app

import (
	"context"
	"os/exec"
)

func externalRouterCmd(ctx context.Context, command string) *exec.Cmd {
	return exec.CommandContext(ctx, "sh", "-c", command)
}
