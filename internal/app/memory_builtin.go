package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

// memoryLoadBuiltinRecordsFromFS materializes an embedded curated-library
// filesystem to a temp directory for the existing filesystem-based record
// audit, then drops the temp copy (records keep their parsed docs in memory).
// Only builtin origin records with a valid attestation and no local blobs can
// become attested; invalid entries are skipped.
func memoryLoadBuiltinRecordsFromFS(fsys fs.FS, evidenceDir string) []*memoryRecord {
	if fsys == nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil
	}
	tmp, err := os.MkdirTemp("", "easyeda-memory-builtin-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmp)
	names := make([]string, 0)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "dm_") && designmemory.ValidRecordID(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []*memoryRecord
	for _, name := range names {
		dst := filepath.Join(tmp, name)
		if err := memoryCopyFSDir(fsys, name, dst); err != nil {
			continue
		}
		rec, res := auditMemoryRecord(dst, designmemory.OriginBuiltin, evidenceDir)
		if rec == nil || !res.Valid {
			continue
		}
		// Paths in the temp copy disappear after return; use a stable origin label.
		rec.Dir = "embedded://" + name
		rec.Validation.Path = rec.Dir
		out = append(out, rec)
	}
	return out
}

func memoryLoadBuiltinRecords(evidenceDir string) []*memoryRecord {
	return memoryLoadBuiltinRecordsFromFS(designmemory.BuiltinData(), evidenceDir)
}

func memoryCopyFSDir(fsys fs.FS, src, dst string) error {
	return fs.WalkDir(fsys, src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.FromSlash(src), filepath.FromSlash(path))
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}
