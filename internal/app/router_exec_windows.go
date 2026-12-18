//go:build windows

package app

import (
	"context"
	"os/exec"
	"syscall"
)

// externalRouterCmd hands cmd.exe the raw command line. Go's default argument
// quoting escapes inner quotes as \" which cmd.exe does not understand; /S
// strips only the outer pair so the quoted path references stay intact.
func externalRouterCmd(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /S /C "` + command + `"`}
	return cmd
}
