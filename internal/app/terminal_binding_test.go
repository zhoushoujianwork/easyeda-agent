package app

import (
	"bytes"
	"encoding/json"
	"github.com/zhoushoujianwork/easyeda-agent/internal/selfupdate"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalBinding(t *testing.T) {
	dir, _ := filepath.Abs("../../.agents/skills")
	v, err := selfupdate.SkillVersionAt(filepath.Join(dir, "easyeda-agent"))
	if err != nil || v == "" {
		t.Fatal(v, err)
	}
	exe, _ := os.Executable()
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDADESK_CLI_PATH", exe)
	t.Setenv("EDADESK_CLI_SHA256", sha256Hex(data))
	for k, val := range map[string]string{"EDADESK_TERMINAL": "1", "EDADESK_DAEMON_HOST": "127.0.0.1", "EDADESK_DAEMON_PORT": "60833", "EDADESK_PROJECT_UUID": "proj", "EDADESK_WINDOW_ID": "win", "EDADESK_CLI_VERSION": version.Version, "EDADESK_SKILL_VERSION": v, "EASYEDA_SKILLS_DIR": dir, "EASYEDA_NO_AUTOSTART": "1", "EASYEDA_SKILL_PRESERVE": "1"} {
		t.Setenv(k, val)
	}
	var buf bytes.Buffer
	if Run([]string{"plugin", "status"}, &buf, &buf) != 0 {
		t.Fatal(buf.String())
	}
	var status struct {
		Tools   []string
		Catalog string
		Skill   activeSkill
	}
	if json.Unmarshal(buf.Bytes(), &status) != nil || len(status.Tools) < 11 || status.Skill.Version != v || len(status.Catalog) != 64 {
		t.Fatal(buf.String())
	}
	root := newRootCmd(io.Discard, io.Discard)
	run, _, _ := root.Find([]string{"plugin", "run"})
	if err := run.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	if err := root.PersistentPreRunE(run, nil); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"ports": "60833-60833", "window": "win", "project": "proj", "host": "127.0.0.1"} {
		if run.Flags().Lookup(k).Value.String() != want {
			t.Fatal(k)
		}
	}
	reject := func(args ...string) {
		t.Helper()
		buf.Reset()
		if Run(args, &buf, &buf) == 0 || !bytes.Contains(buf.Bytes(), []byte("EdaDesk")) {
			t.Fatal(args, buf.String())
		}
	}
	for _, k := range []string{"ports", "window", "project", "host", "doc"} {
		reject("plugin", "run", "project_context", "--"+k, "other")
	}
	reject("skill", "read", "--stage", "schematic", "--skill-root", dir)
	reject("daemon", "health")
	if Run([]string{"skill", "read", "--stage", "schematic", "--index"}, io.Discard, &buf) != 0 {
		t.Fatal(buf.String())
	}
	for _, k := range []string{"EDADESK_CLI_SHA256", "EDADESK_CLI_PATH", "EDADESK_WINDOW_ID", "EDADESK_PROJECT_UUID", "EDADESK_DAEMON_HOST", "EDADESK_DAEMON_PORT", "EDADESK_SKILL_VERSION", "EDADESK_CLI_VERSION", "EASYEDA_NO_AUTOSTART"} {
		t.Run(k, func(t *testing.T) { t.Setenv(k, ""); reject("plugin", "run", "project_context") })
	}
}
