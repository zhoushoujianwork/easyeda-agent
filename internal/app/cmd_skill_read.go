package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
)

// These are chapter routes, not a second copy of the engineering rules.
var skillStageChapters = map[string][]string{
	"requirements": {"references/design-flow.md", "references/design-decisions.md", "references/part-selection.md"},
	"schematic":    {"references/schematic-data.md", "references/auto-layout-sop.md", "references/schematic-placement.md", "references/schematic-wiring.md"},
	"pcb-init":     {"references/pcb-config.md", "references/pcb-layout.md", "references/pcb-design-rules.md"},
	"pcb-layout":   {"references/pcb-layout.md", "references/pcb-design-rules.md"},
	"pcb-routing":  {"references/pcb-routing.md", "references/pcb-design-rules.md"},
	"check":        {"references/pcb.md", "references/pcb-design-rules.md", "references/delivery-report.md", "references/design-drawings.md"},
	"enclosure":    {"references/pcb.md", "references/pcb-layout.md"},
	"delivery":     {"references/design-drawings.md", "references/delivery-report.md", "references/pcb-design-rules.md"},
}

type skillChapterRead struct {
	Path    string `json:"path"`
	Section string `json:"section,omitempty"`
	SHA256  string `json:"sha256"`
	Content string `json:"content"`
}

// skillSectionIndex is one heading (level 2 or 3, outside code fences) of a chapter.
// A section runs to the next heading of the same or a higher level, so a level 2 section
// includes its level 3 subsections; chars counts that whole span.
type skillSectionIndex struct {
	N       int    `json:"n"`
	Level   int    `json:"level"`
	Heading string `json:"heading"`
	Chars   int    `json:"chars"`
}

type skillChapterIndex struct {
	Path     string              `json:"path"`
	SHA256   string              `json:"sha256"`
	Chars    int                 `json:"chars"`
	Sections []skillSectionIndex `json:"sections"`
}

type skillStageRead struct {
	SchemaVersion int    `json:"schemaVersion"`
	Stage         string `json:"stage"`
	CLIVersion    string `json:"cliVersion"`
	SkillVersion  string `json:"skillVersion"`
	SourceRoot    string `json:"sourceRoot"`
	SHA256        string `json:"sha256"`
	// Mode is empty for the full stage read, "index" or "sections" otherwise.
	Mode string `json:"mode,omitempty"`
	// StageSHA256 is the full stage manifest an index or section read was taken from.
	StageSHA256 string              `json:"stageSha256,omitempty"`
	Chapters    []skillChapterRead  `json:"chapters"`
	Index       []skillChapterIndex `json:"index,omitempty"`
	Usage       string              `json:"usage,omitempty"`
	Limitation  string              `json:"limitation"`
}

func newSkillReadCmd(stdout io.Writer) *cobra.Command {
	var stage, root string
	var index bool
	var sections []string
	c := &cobra.Command{Use: "read", Short: "Read actual stage Skill chapters offline with source hashes (no EDA calls)",
		Long: "Without --index or --section the entry and every chapter of the stage are returned in full.\n" +
			"--index returns the entry in full plus a heading index (n, level, heading, chars) of each stage chapter; then\n" +
			"--section <path>#<n|heading> (repeatable) or --section <path> returns only those sections or chapters.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, ok := skillStageChapters[stage]; !ok {
				return fmt.Errorf("unknown Skill stage %q; use requirements|schematic|pcb-init|pcb-layout|pcb-routing|check|enclosure|delivery", stage)
			}
			if index && len(sections) > 0 {
				return fmt.Errorf("use either --index or --section")
			}
			if root == "" {
				entry, err := (skillAsset{name: "SKILL.md", rels: []string{"easyeda-agent/SKILL.md"}, flagHint: "--skill-root"}).resolve("")
				if err != nil {
					return err
				}
				root = filepath.Dir(entry)
			}
			result, err := readSkillStage(root, stage)
			if err == nil && index {
				result = skillStageIndex(result)
			} else if err == nil && len(sections) > 0 {
				result, err = skillStageSections(root, result, sections)
			}
			if err != nil {
				return err
			}
			return writeJSON(stdout, result)
		}}
	c.Flags().StringVar(&stage, "stage", "", "required design stage; PCB uses pcb-init, pcb-layout and pcb-routing separately")
	c.Flags().StringVar(&root, "skill-root", "", "explicit local Skill directory; otherwise use the installed Skill resolver")
	c.Flags().BoolVar(&index, "index", false, "return the entry in full and a heading index of the stage chapters instead of their text")
	c.Flags().StringArrayVar(&sections, "section", nil, "references/<name>.md or references/<name>.md#<n|heading> from the index; repeatable")
	return c
}

func readSkillStage(root, stage string) (*skillStageRead, error) {
	paths, ok := skillStageChapters[stage]
	if !ok {
		return nil, fmt.Errorf("unknown Skill stage %q", stage)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("Skill root: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	report := &skillStageRead{SchemaVersion: 1, Stage: stage, CLIVersion: version.Version, SourceRoot: root,
		Limitation: "Chapters supplied to the caller; reading is not proof of rule execution or engineering acceptance. Follow linked references when relevant; unknown evidence stays unverified."}
	manifest := sha256.New()
	fmt.Fprintf(manifest, "%s\x00", stage)
	for _, path := range append([]string{"SKILL.md"}, paths...) {
		chapter, err := readSkillChapter(root, path)
		if err != nil {
			return nil, err
		}
		report.Chapters = append(report.Chapters, chapter)
		fmt.Fprintf(manifest, "%s\x00%s\x00", path, chapter.SHA256)
	}
	match := regexp.MustCompile(`(?m)^  version: "([^"]+)"\s*$`).FindStringSubmatch(report.Chapters[0].Content)
	if len(match) != 2 {
		return nil, fmt.Errorf("Skill entry lacks metadata.version")
	}
	report.SkillVersion = match[1]
	report.SHA256 = hex.EncodeToString(manifest.Sum(nil))
	return report, nil
}

var skillHeading = regexp.MustCompile(`^(#{2,3})\s+(.+?)\s*#*\s*$`)

type skillSection struct {
	index   skillSectionIndex
	content string
}

// splitSkillSections cuts a chapter at its level 2 and 3 headings outside code fences; a level 2
// section then also carries its level 3 subsections.
// Text before the first such heading is section 0 (omitted when blank).
func splitSkillSections(content string) []skillSection {
	var out []skillSection
	var b strings.Builder
	current := skillSectionIndex{N: 0, Level: 1, Heading: "(chapter opening)"}
	flush := func() {
		text := b.String()
		if current.N > 0 || strings.TrimSpace(text) != "" {
			current.Chars = utf8.RuneCountInString(text)
			out = append(out, skillSection{current, text})
		}
		b.Reset()
	}
	fence := false
	n := 0
	for _, line := range strings.SplitAfter(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = !fence
		}
		if !fence {
			if m := skillHeading.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
				flush()
				n++
				current = skillSectionIndex{N: n, Level: len(m[1]), Heading: m[2]}
			}
		}
		b.WriteString(line)
	}
	flush()
	// Widen each level 2 section over the level 3 subsections that follow it.
	for i := range out {
		if out[i].index.Level != 2 {
			continue
		}
		var span strings.Builder
		span.WriteString(out[i].content)
		for j := i + 1; j < len(out) && out[j].index.Level > 2; j++ {
			span.WriteString(out[j].content)
		}
		out[i].content = span.String()
		out[i].index.Chars = utf8.RuneCountInString(out[i].content)
	}
	return out
}

const skillIndexUsage = "Entry rules are complete above; chapter text is not. Before a kind of work read the sections it needs with " +
	"skill read --stage <stage> --section <path>#<n> (repeatable; <path> alone reads the whole chapter). Do not act on a rule you have not read."

func skillStageIndex(full *skillStageRead) *skillStageRead {
	out := *full
	out.Mode, out.StageSHA256, out.Usage = "index", full.SHA256, skillIndexUsage
	if full.Stage == "pcb-routing" || full.Stage == "check" {
		out.Usage = routingReview + "\n" + out.Usage
	}
	if full.Stage == "pcb-layout" || full.Stage == "check" {
		out.Usage = layoutReview + "\n" + out.Usage
	}
	if full.Stage == "pcb-init" || full.Stage == "pcb-layout" {
		out.Usage = boardSetupGuide + "\n" + out.Usage
	}
	out.Chapters = full.Chapters[:1]
	out.Index = nil
	manifest := sha256.New()
	fmt.Fprintf(manifest, "index\x00%s\x00", full.SHA256)
	for _, chapter := range full.Chapters[1:] {
		entry := skillChapterIndex{Path: chapter.Path, SHA256: chapter.SHA256, Chars: utf8.RuneCountInString(chapter.Content)}
		for _, section := range splitSkillSections(chapter.Content) {
			entry.Sections = append(entry.Sections, section.index)
		}
		out.Index = append(out.Index, entry)
	}
	out.SHA256 = hex.EncodeToString(manifest.Sum(nil))
	return &out
}

var skillSectionPath = regexp.MustCompile(`^references/[a-z0-9-]+\.md$`)

// skillStageSections returns the requested chapters or sections. Any reference chapter of the
// Skill may be named, since stage chapters link to others; it is read from the same root.
func skillStageSections(root string, full *skillStageRead, selectors []string) (*skillStageRead, error) {
	out := *full
	out.Mode, out.StageSHA256, out.Index, out.Chapters = "sections", full.SHA256, nil, nil
	loaded := map[string]string{}
	for _, chapter := range full.Chapters {
		loaded[chapter.Path] = chapter.Content
	}
	root = full.SourceRoot // resolved and absolute, as readSkillStage used it
	seen := map[string]bool{}
	manifest := sha256.New()
	fmt.Fprintf(manifest, "sections\x00%s\x00", full.SHA256)
	for _, selector := range selectors {
		path, want, _ := strings.Cut(strings.TrimSpace(selector), "#")
		if !skillSectionPath.MatchString(path) {
			return nil, fmt.Errorf("--section %q: use references/<name>.md or references/<name>.md#<n|heading> from --index", selector)
		}
		content, ok := loaded[path]
		if !ok {
			chapter, err := readSkillChapter(root, path)
			if err != nil {
				return nil, err
			}
			content, loaded[path] = chapter.Content, chapter.Content
		}
		var picked []skillChapterRead
		if want == "" {
			picked = []skillChapterRead{{Path: path, Content: content}}
		} else {
			for _, section := range splitSkillSections(content) {
				if want == fmt.Sprint(section.index.N) || strings.EqualFold(want, section.index.Heading) {
					picked = append(picked, skillChapterRead{Path: path, Section: fmt.Sprintf("%d %s", section.index.N, section.index.Heading), Content: section.content})
					break
				}
			}
			if len(picked) == 0 {
				return nil, fmt.Errorf("--section %q: no such section; run skill read --stage %s --index", selector, full.Stage)
			}
		}
		for _, item := range picked {
			key := item.Path + "#" + item.Section
			if seen[key] {
				continue
			}
			seen[key] = true
			hash := sha256.Sum256([]byte(item.Content))
			item.SHA256 = hex.EncodeToString(hash[:])
			fmt.Fprintf(manifest, "%s\x00%s\x00%s\x00", item.Path, item.Section, item.SHA256)
			out.Chapters = append(out.Chapters, item)
		}
	}
	out.SHA256 = hex.EncodeToString(manifest.Sum(nil))
	return &out, nil
}

// readSkillChapter reads one chapter below an already resolved root, refusing escapes and bad text.
func readSkillChapter(root, path string) (skillChapterRead, error) {
	real, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return skillChapterRead{}, fmt.Errorf("required Skill chapter %s: %w", path, err)
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return skillChapterRead{}, fmt.Errorf("Skill chapter %s escapes the selected root", path)
	}
	f, err := os.Open(real)
	if err != nil {
		return skillChapterRead{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	f.Close()
	if err != nil {
		return skillChapterRead{}, err
	}
	if len(data) > 1024*1024 || len(strings.TrimSpace(string(data))) == 0 || !utf8.Valid(data) {
		return skillChapterRead{}, fmt.Errorf("Skill chapter %s is empty, oversized or invalid UTF-8", path)
	}
	hash := sha256.Sum256(data)
	return skillChapterRead{Path: path, SHA256: hex.EncodeToString(hash[:]), Content: string(data)}, nil
}
