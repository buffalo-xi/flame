package agent

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/storage"
)

// The manifest is the allowlist: `file` comes from the model, so a path it does not list must be refused before anything
// is opened - "../agents/other/AGENT.md" would otherwise read outside the frozen snapshot.
func TestVersionFileContentRefusesPathsOutsideTheManifest(t *testing.T) {
	st := storage.NewFilesystemStorage(t.TempDir())
	if err := st.WriteFile(context.Background(), "versions/agents/poet/v1/AGENT.md", []byte("# v1")); err != nil {
		t.Fatal(err)
	}
	files := []assetpack.FileEntry{{Path: "AGENT.md", Size: 4}}

	if _, _, err := versionFileContent(context.Background(), st, "versions/agents/poet/v1", files, "../poet/AGENT.md"); err == nil ||
		!strings.Contains(err.Error(), "not part of this version") {
		t.Fatalf("err = %v, want the manifest to refuse the path", err)
	}
	// The error has to be answerable in one step: it names real paths from the manifest.
	_, _, err := versionFileContent(context.Background(), st, "versions/agents/poet/v1", files, "nope.md")
	if err == nil || !strings.Contains(err.Error(), "AGENT.md") {
		t.Fatalf("err = %v, want the manifest preview inside it", err)
	}

	content, truncated, err := versionFileContent(context.Background(), st, "versions/agents/poet/v1", files, "AGENT.md")
	if err != nil || truncated || content != "# v1" {
		t.Fatalf("read = (%q, %v, %v), want the body untouched", content, truncated, err)
	}
}

// A body above the cap comes back cut and flagged, on a rune boundary: half a multi-byte character would make the tool
// result invalid UTF-8, which is worse than a slightly shorter answer.
func TestVersionFileContentTruncatesOnRuneBoundary(t *testing.T) {
	st := storage.NewFilesystemStorage(t.TempDir())
	body := strings.Repeat("流", tools.MaxVersionFileBytes) // 3 bytes per rune: the cap lands mid-rune
	if err := st.WriteFile(context.Background(), "versions/skills/x/v1/SKILL.md", []byte(body)); err != nil {
		t.Fatal(err)
	}
	files := []assetpack.FileEntry{{Path: "SKILL.md", Size: int64(len(body))}}

	content, truncated, err := versionFileContent(context.Background(), st, "versions/skills/x/v1", files, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("an oversized body must be reported as truncated")
	}
	if len(content) > tools.MaxVersionFileBytes || len(content) == 0 {
		t.Fatalf("content length = %d, want it capped at %d", len(content), tools.MaxVersionFileBytes)
	}
	if !utf8.ValidString(content) {
		t.Fatal("the cut must not split a rune")
	}
}

// A row whose directory disappeared (history cleaned up by hand) is a read error naming the file - not a missing version.
func TestVersionFileContentMissingBody(t *testing.T) {
	st := storage.NewFilesystemStorage(t.TempDir())
	files := []assetpack.FileEntry{{Path: "AGENT.md", Size: 4}}
	_, _, err := versionFileContent(context.Background(), st, "versions/agents/gone/v1", files, "AGENT.md")
	if err == nil || !strings.Contains(err.Error(), "AGENT.md") {
		t.Fatalf("err = %v, want a read error naming the file", err)
	}
}

// versionFiles projects a manifest without the digest: the tool result is for reading, not for verifying a package.
func TestVersionFilesDropsTheDigest(t *testing.T) {
	out := versionFiles([]assetpack.FileEntry{{Path: "AGENT.md", Size: 12, SHA256: "abc"}})
	if len(out) != 1 || out[0].Path != "AGENT.md" || out[0].Size != 12 {
		t.Fatalf("projection = %+v, want path and size only", out)
	}
}
