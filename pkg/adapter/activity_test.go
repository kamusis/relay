package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileActivitySignatureTracksFilesAndSidecarDirs(t *testing.T) {
	tmp := t.TempDir()
	jsonl := filepath.Join(tmp, "sess-1.jsonl")
	sidecarDir := filepath.Join(tmp, "sess-1")

	// Missing paths produce an empty signature without error.
	if sig := FileActivitySignature([]string{jsonl, sidecarDir}); sig != "" {
		t.Fatalf("expected empty signature for missing paths, got %q", sig)
	}

	// Creating transcript changes signature.
	if err := os.WriteFile(jsonl, []byte("{\"type\":\"user\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sig1 := FileActivitySignature([]string{jsonl, sidecarDir})
	if sig1 == "" {
		t.Fatal("expected non-empty signature after file creation")
	}

	// Appending to transcript changes signature.
	if err := os.WriteFile(jsonl, []byte("{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sig2 := FileActivitySignature([]string{jsonl, sidecarDir})
	if sig2 == sig1 {
		t.Fatalf("expected signature change after file append; both were %q", sig2)
	}

	// Writing inside sibling subagent directory also changes signature.
	subDir := filepath.Join(sidecarDir, "subagents")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "agent-1.jsonl")
	if err := os.WriteFile(subFile, []byte("{\"step\":1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sig3 := FileActivitySignature([]string{jsonl, sidecarDir})
	if sig3 == sig2 {
		t.Fatalf("expected signature change after subagent write; both were %q", sig3)
	}

	// Touching mtime alone changes signature even when size is unchanged.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(subFile, future, future); err != nil {
		t.Fatal(err)
	}
	sig4 := FileActivitySignature([]string{jsonl, sidecarDir})
	if sig4 == sig3 {
		t.Fatalf("expected signature change after mtime update; both were %q", sig4)
	}
}

func TestProjectDirActivityPathsSkipsMemoryAndMatchesWorkspace(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	slugFn := func(p string) string {
		return strings.ReplaceAll(filepath.Clean(p), string(os.PathSeparator), "-")
	}
	projDir := filepath.Join(tmp, "projects")
	slugDir := filepath.Join(projDir, slugFn(ws))
	if err := os.MkdirAll(filepath.Join(slugDir, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(slugDir, "sess-abc", "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slugDir, "memory", "notes.md"), []byte("memo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slugDir, "sess-abc.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slugDir, "sess-abc", "subagents", "s.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	paths := ProjectDirActivityPaths(projDir, ws, slugFn)
	sig := FileActivitySignature(paths)
	if !strings.Contains(sig, "sess-abc.jsonl") {
		t.Fatalf("expected sess-abc.jsonl in signature, got %q", sig)
	}
	if !strings.Contains(sig, "subagents") {
		t.Fatalf("expected subagents file in signature, got %q", sig)
	}
	if strings.Contains(sig, "memory") {
		t.Fatalf("expected memory directory to be excluded, got %q", sig)
	}
}
