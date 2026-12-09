package adapter

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileActivitySignature computes a deterministic fingerprint over the given file and
// directory paths using each regular file's path, byte size, and nanosecond mtime.
// Directories are walked recursively so sidecar writes (such as subagent transcripts
// or tool outputs) are observed as active progress. Missing or unreadable paths are
// ignored; returns an empty string when no regular files exist.
func FileActivitySignature(paths []string) string {
	seen := make(map[string]string)

	recordFile := func(p string, info fs.FileInfo) {
		if info == nil || info.IsDir() {
			return
		}
		clean := filepath.Clean(p)
		seen[clean] = fmt.Sprintf("%s|%d|%d", clean, info.Size(), info.ModTime().UnixNano())
	}

	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			recordFile(p, info)
			continue
		}
		_ = filepath.WalkDir(p, func(walkPath string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			recordFile(walkPath, fi)
			return nil
		})
	}

	if len(seen) == 0 {
		return ""
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(seen[k])
	}
	return sb.String()
}

// ProjectDirActivityPaths collects session transcript files (*.jsonl) and session
// subdirectories (excluding "memory") under projectsDir for all slug variants of workspace.
// If workspace is empty, returns nil.
func ProjectDirActivityPaths(projectsDir, workspace string, slugFn func(string) string) []string {
	variants := WorkspacePathVariants(workspace)
	if len(variants) == 0 || slugFn == nil {
		return nil
	}

	slugs := make(map[string]struct{}, len(variants))
	for _, v := range variants {
		if slug := slugFn(v); slug != "" {
			slugs[slug] = struct{}{}
		}
	}

	var paths []string
	for slug := range slugs {
		slugDir := filepath.Join(projectsDir, slug)
		entries, err := os.ReadDir(slugDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				if name == "memory" {
					continue
				}
				paths = append(paths, filepath.Join(slugDir, name))
			} else if strings.HasSuffix(name, ".jsonl") {
				paths = append(paths, filepath.Join(slugDir, name))
			}
		}
	}
	return paths
}
