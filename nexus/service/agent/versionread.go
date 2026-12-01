package agent

// Shared reading for the three directory-snapshot version domains (agents / skills / custom tools).
//
// A version of those domains is a row plus a directory: the row holds the metadata and a manifest (path / size / sha256),
// the bodies live in versions/<kind>/<name>/v<n>/. Every read_*_version call therefore does the same two things -
// project the manifest, read one file out of the version directory - and doing that three times would be three places to
// get the path check wrong.
//
// Flow versions are not here: their definition is database columns, so reading one is one SELECT (see flows.go).

import (
	"context"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"flame/nexus/service/agent/tools"
	"flame/nexus/shared/assetpack"
	"flame/nexus/shared/storage"
)

// versionFiles projects a manifest for a tool result.
func versionFiles(files []assetpack.FileEntry) []tools.VersionFile {
	out := make([]tools.VersionFile, 0, len(files))
	for _, f := range files {
		out = append(out, tools.VersionFile{Path: f.Path, Size: f.Size})
	}
	return out
}

// versionFileContent reads one file out of a frozen version directory.
//
// rel comes from the model and the version directory is a real directory, so the manifest is the allowlist: a path it does
// not list is refused before anything is opened - "../agents/<other>/AGENT.md" would otherwise read outside the snapshot.
//
// The body is capped at tools.MaxVersionFileBytes on a rune boundary; truncated reports the cut rather than silently
// shortening the answer. A row that exists while its directory does not (history cleaned up by hand) surfaces as a read
// error naming the file, which is the truth - it is not a missing version.
func versionFileContent(ctx context.Context, st storage.Storage, dir string, files []assetpack.FileEntry, rel string) (string, bool, error) {
	if !manifestHas(files, rel) {
		return "", false, fmt.Errorf("%q is not part of this version: pick a path from `files` (%s)", rel, manifestPreview(files))
	}
	if st == nil {
		return "", false, fmt.Errorf("storage not ready: the body of %q cannot be read", rel)
	}
	data, err := st.ReadFile(ctx, path.Join(dir, rel))
	if err != nil {
		return "", false, fmt.Errorf("failed to read %q from this version: %w", rel, err)
	}
	if len(data) > tools.MaxVersionFileBytes {
		cut := tools.MaxVersionFileBytes
		for cut > 0 && !utf8.RuneStart(data[cut]) {
			cut--
		}
		return string(data[:cut]), true, nil
	}
	return string(data), false, nil
}

func manifestHas(files []assetpack.FileEntry, rel string) bool {
	for _, f := range files {
		if f.Path == rel {
			return true
		}
	}
	return false
}

// manifestPreview names a few paths so a wrong `file` argument is answerable in one step instead of another round trip.
func manifestPreview(files []assetpack.FileEntry) string {
	if len(files) == 0 {
		return "the manifest is empty"
	}
	const shown = 8
	names := make([]string, 0, shown)
	for i, f := range files {
		if i == shown {
			break
		}
		names = append(names, f.Path)
	}
	out := strings.Join(names, ", ")
	if len(files) > shown {
		out += fmt.Sprintf(", ... (%d files)", len(files))
	}
	return out
}
