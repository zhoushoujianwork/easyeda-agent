package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func skillReadFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("---\nmetadata:\n  version: \"1.2.3\"\n---\nActual entry\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "references"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, paths := range skillStageChapters {
		for _, path := range paths {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte("# Real chapter\n"+path+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func TestSkillReadUsesActualRootContentAndHashes(t *testing.T) {
	root := skillReadFixture(t)
	var out bytes.Buffer
	cmd := newSkillCmd(&out, &out)
	cmd.SetArgs([]string{"read", "--stage", "pcb-routing", "--skill-root", root})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var before skillStageRead
	if err := json.Unmarshal(out.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before.SkillVersion != "1.2.3" || len(before.Chapters) != 3 || len(before.SHA256) != 64 {
		t.Fatal(before)
	}
	path := filepath.Join(root, "references", "pcb-routing.md")
	if err := os.WriteFile(path, []byte("# Updated routing\nUse measured geometry\n"), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := readSkillStage(root, "pcb-routing")
	if err != nil {
		t.Fatal(err)
	}
	if before.SHA256 == after.SHA256 || before.Chapters[1].SHA256 == after.Chapters[1].SHA256 || after.Chapters[1].Content != "# Updated routing\nUse measured geometry\n" {
		t.Fatal(after)
	}
	if before.Chapters[0] != after.Chapters[0] {
		t.Fatal("unmodified entry changed")
	}
}

func TestSkillReadRefusesMissingEscapedAndInvalidChapters(t *testing.T) {
	for _, mode := range []string{"missing", "escape", "empty", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			root := skillReadFixture(t)
			path := filepath.Join(root, "references", "pcb-routing.md")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "escape":
				outside := filepath.Join(t.TempDir(), "foreign.md")
				if err := os.WriteFile(outside, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, path); err != nil {
					t.Skip(err)
				}
			case "empty":
				if err := os.WriteFile(path, []byte(" \n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				if err := os.WriteFile(path, []byte{0xff}, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if result, err := readSkillStage(root, "pcb-routing"); err == nil || result != nil {
				t.Fatalf("accepted %s", mode)
			}
		})
	}
	if _, err := readSkillStage(skillReadFixture(t), "../../foreign"); err == nil {
		t.Fatal("unknown stage accepted")
	}
}

func TestSkillReadRoutesAllStagesToExistingPublicChapters(t *testing.T) {
	root := filepath.Join("..", "..", ".agents", "skills", "easyeda-agent")
	for stage := range skillStageChapters {
		if _, err := readSkillStage(root, stage); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
	}
}

func TestSkillReadIndexAndSections(t *testing.T) {
	root := skillReadFixture(t)
	chapter := "# Routing\nopening\n## 1 Width\n### 1.1 Power\npower text\n```\n## not a heading\n```\n### 1.2 Signal\nsignal text\n## 2 Vias\nvia text\n"
	if err := os.WriteFile(filepath.Join(root, "references", "pcb-routing.md"), []byte(chapter), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (skillStageRead, error) {
		var out bytes.Buffer
		cmd := newSkillCmd(&out, &out)
		cmd.SetArgs(append([]string{"read", "--stage", "pcb-routing", "--skill-root", root}, args...))
		var value skillStageRead
		if err := cmd.Execute(); err != nil {
			return value, err
		}
		return value, json.Unmarshal(out.Bytes(), &value)
	}
	full, err := run()
	if err != nil {
		t.Fatal(err)
	}
	index, err := run("--index")
	if err != nil {
		t.Fatal(err)
	}
	if index.Mode != "index" || index.StageSHA256 != full.SHA256 || index.SHA256 == full.SHA256 || len(index.Chapters) != 1 || index.Chapters[0] != full.Chapters[0] || len(index.Index) != 2 {
		t.Fatalf("index %+v", index)
	}
	sections := index.Index[0].Sections
	if index.Index[0].Path != "references/pcb-routing.md" || len(sections) != 5 || sections[1].Heading != "1 Width" || sections[1].Level != 2 || sections[3].Heading != "1.2 Signal" {
		t.Fatalf("sections %+v", sections)
	}
	picked, err := run("--section", "references/pcb-routing.md#1", "--section", "references/pcb-routing.md#2 Vias", "--section", "references/pcb-routing.md#1")
	if err != nil {
		t.Fatal(err)
	}
	if picked.Mode != "sections" || picked.StageSHA256 != full.SHA256 || len(picked.Chapters) != 2 {
		t.Fatalf("picked %+v", picked)
	}
	width := picked.Chapters[0]
	if width.Section != "1 1 Width" || width.Content != "## 1 Width\n### 1.1 Power\npower text\n```\n## not a heading\n```\n### 1.2 Signal\nsignal text\n" || len(width.SHA256) != 64 {
		t.Fatalf("level 2 section carries its subsections: %+v", width)
	}
	if picked.Chapters[1].Content != "## 2 Vias\nvia text\n" {
		t.Fatalf("by heading %+v", picked.Chapters[1])
	}
	whole, err := run("--section", "references/pcb-design-rules.md")
	if err != nil || len(whole.Chapters) != 1 || whole.Chapters[0].Content != full.Chapters[2].Content {
		t.Fatalf("whole chapter %+v %v", whole, err)
	}
	for _, bad := range [][]string{{"--section", "references/pcb-routing.md#9"}, {"--section", "../SKILL.md"}, {"--section", "SKILL.md"}, {"--index", "--section", "references/pcb-routing.md"}} {
		if _, err := run(bad...); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestSkillReadRelativeRootUnderLinkedWorkingDirectory(t *testing.T) {
	root := skillReadFixture(t)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, link); err != nil {
		t.Skip(err)
	}
	t.Chdir(link)
	t.Setenv("PWD", link)
	got, err := readSkillStage(".", "schematic")
	if err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || got.SourceRoot != real {
		t.Fatal(got.SourceRoot, real, err)
	}
}
