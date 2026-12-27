package selfupdate

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// linkDir makes link reach target the way users share one Skill install
// between clients: a junction on Windows (no privilege needed), a symlink
// elsewhere.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v\n%s", err, output)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// assertStillLinked fails when link was swapped for a real directory.
func assertStillLinked(t *testing.T, link, target string) {
	t.Helper()
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.IsDir() {
		t.Fatalf("%s was replaced by a real directory", link)
	}
	a, errA := os.Stat(link)
	b, errB := os.Stat(target)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Fatalf("%s no longer reaches %s (%v, %v)", link, target, errA, errB)
	}
}

func setSkillHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

func TestSyncSkillsUpdatesLinkedSkillDirInPlace(t *testing.T) {
	home := setSkillHome(t)
	shared := filepath.Join(home, ".agents", "skills", SkillName)
	if err := os.MkdirAll(shared, 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"SKILL.md": "OLD", "retired.md": "gone", versionMarker: "0.8.3\n"} {
		if err := os.WriteFile(filepath.Join(shared, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	claude := filepath.Join(home, ".claude", "skills", SkillName)
	linkDir(t, shared, claude)
	serveRelease(t, "0.9.0", makeVersionedTarball(t, "0.9.0", map[string]string{"SKILL.md": "NEW"}, false))

	res, err := SyncSkills(context.Background(), SyncOptions{TargetVersion: "0.9.0", Clients: []string{"claude"}}, nil)
	if err != nil || res.Changed != 1 {
		t.Fatalf("sync changed=%d err=%v", res.Changed, err)
	}
	assertStillLinked(t, claude, shared)
	if got := readMarker(shared); got != "0.9.0" {
		t.Fatalf("link target marker=%q want 0.9.0", got)
	}
	if b, _ := os.ReadFile(filepath.Join(shared, "SKILL.md")); string(b) != skillDocument("0.9.0", "NEW") {
		t.Fatalf("link target SKILL.md=%q", b)
	}
	if _, err := os.Stat(filepath.Join(shared, "retired.md")); !os.IsNotExist(err) {
		t.Fatalf("retired file survived in link target: %v", err)
	}
	for _, dir := range []string{filepath.Dir(claude), filepath.Dir(shared)} {
		if left, _ := filepath.Glob(filepath.Join(dir, ".easyeda-skill-*")); len(left) != 0 {
			t.Fatalf("staging or backup left behind: %v", left)
		}
	}
}

// nativeVersionBinary builds an executable that answers --version like the
// CLI, so Install's execution check runs on every platform.
func nativeVersionBinary(t *testing.T, version string) []byte {
	t.Helper()
	work := t.TempDir()
	source := filepath.Join(work, "version.go")
	program := "package main\nimport \"os\"\nfunc main() { _, _ = os.Stdout.WriteString(\"easyeda-agent v" + version + "\\n\") }\n"
	if err := os.WriteFile(source, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	built := filepath.Join(work, "fixture.exe")
	build := exec.Command("go", "build", "-o", built, source)
	build.Dir = work
	build.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off",
		"CGO_ENABLED=0", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build native fixture: %v\n%s", err, output)
	}
	image, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func TestLocalInstallKeepsLinkedSkillDir(t *testing.T) {
	home := setSkillHome(t)
	shared := filepath.Join(home, ".agents", "skills", SkillName)
	if err := os.MkdirAll(shared, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "old.md"), []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(home, ".claude", "skills", SkillName)
	linkDir(t, shared, claude)
	b, err := ReadLocalBundle(localFixture(t, "1.4.9-dev.1", false))
	if err != nil {
		t.Fatal(err)
	}
	b.Binary = nativeVersionBinary(t, "1.4.9-dev.1")
	bin := filepath.Join(home, "easyeda.exe")
	if err := os.WriteFile(bin, []byte("original binary"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := b.Install(bin, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertStillLinked(t, claude, shared)
	if err := b.CheckSkill(claude); err != nil {
		t.Fatalf("check through link: %v", err)
	}
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(shared), ".easyeda-local-backup-*"))
	backedUp := false
	for _, backup := range backups {
		if data, err := os.ReadFile(filepath.Join(backup, "old.md")); err == nil && string(data) == "original" {
			backedUp = true
		}
	}
	if !backedUp {
		t.Fatalf("original Skill content missing from backups %v", backups)
	}
}
