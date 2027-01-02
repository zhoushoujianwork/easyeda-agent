package app

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/selfupdate"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
)

// The local harness inherits a snapshot, not authority to approve desktop writes.
// A reconnect requires a new snapshot. Do not search for a substitute window.
func bindTerminal(cmd *cobra.Command, cfg *appConfig) error {
	env := os.Getenv
	if env("EDADESK_DAEMON_PORT") == "" && env("EDADESK_PROJECT_UUID") == "" && env("EDADESK_DAEMON_HOST") == "" && env("EDADESK_WINDOW_ID") == "" && env("EDADESK_TERMINAL") == "" {
		return nil
	}
	switch cmd.CommandPath() {
	case "easyeda version", "easyeda plugin catalog":
		return nil
	case "easyeda skill read", "easyeda plugin run", "easyeda plugin status":
	default:
		return fmt.Errorf("EdaDesk terminal supports read-only plugin tools and skill read; use desktop approval for engineering changes")
	}
	root := env("EASYEDA_SKILLS_DIR")
	dir := filepath.Join(root, "easyeda-agent")
	if !filepath.IsAbs(root) || !sameTerminalExecutable(env("EDADESK_CLI_PATH"), env("EDADESK_CLI_SHA256")) {
		return fmt.Errorf("EdaDesk terminal binary or Skill root changed; reopen terminal")
	}
	v, err := selfupdate.SkillVersionAt(dir)
	if err != nil || v == "" || v != env("EDADESK_SKILL_VERSION") || strings.TrimPrefix(version.Version, "v") != strings.TrimPrefix(env("EDADESK_CLI_VERSION"), "v") {
		return fmt.Errorf("EdaDesk CLI/Skill binding unavailable or changed; reopen terminal")
	}
	if cmd.CommandPath() == "easyeda plugin status" {
		return nil
	}
	if cmd.CommandPath() == "easyeda skill read" {
		return pinTerminalFlag(cmd, "skill-root", dir)
	}
	host, port, project, window := env("EDADESK_DAEMON_HOST"), env("EDADESK_DAEMON_PORT"), env("EDADESK_PROJECT_UUID"), env("EDADESK_WINDOW_ID")
	p, err := strconv.Atoi(port)
	if host != "127.0.0.1" || err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port || strings.TrimSpace(project) == "" || strings.TrimSpace(window) == "" || env("EASYEDA_NO_AUTOSTART") != "1" || env("EASYEDA_SKILL_PRESERVE") != "1" {
		return fmt.Errorf("incomplete EdaDesk terminal target; reconnect and reopen terminal")
	}
	for k, v := range map[string]string{"host": host, "ports": port + "-" + port, "project": project, "window": window} {
		if err := pinTerminalFlag(cmd, k, v); err != nil {
			return err
		}
	}
	if cfg.doc != "" {
		return fmt.Errorf("EdaDesk read tools cannot switch documents")
	}
	return nil
}

func pinTerminalFlag(cmd *cobra.Command, key, value string) error {
	f := cmd.Flags().Lookup(key)
	if f == nil || f.Changed && f.Value.String() != value {
		return fmt.Errorf("conflicting EdaDesk --%s", key)
	}
	return cmd.Flags().Set(key, value)
}

func sameTerminalExecutable(path, digest string) bool {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(path) || len(digest) != 64 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	f, err := os.Open(exe)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return false
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && fmt.Sprintf("%x", h.Sum(nil)) == digest
}
