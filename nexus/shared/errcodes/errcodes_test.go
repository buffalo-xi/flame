package errcodes

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The three shapes a code takes at a call site, mirroring the extraction in scripts/check-locale.ps1 so that a
// code the gate can see is a code this test can see. A code built at run time (quota.* picked by metric,
// agent.ConfigError's own Code field travelling in a variable) has no literal to find and is documented in
// nexus/docs/error-codes.md instead of being guessed at here.
var (
	errCodePattern = regexp.MustCompile(`xhttp\.ErrCode(?:Data|Quota)?\(\s*c\s*,\s*"([A-Za-z0-9_.\-]+)"`)
	rpcCodePattern = regexp.MustCompile(`writeRPCErrorCode\(\s*[^,()]+,\s*[^,()]+,\s*[^,()]+,\s*"([A-Za-z0-9_.\-]+)"`)
	cfgCodePattern = regexp.MustCompile(`Code:\s*"([A-Za-z0-9_.\-]+)"`)
)

// TestCodesAreSortedAndUnique keeps the list usable as a readable diff: an entry added in the wrong place
// shows up as a failed test rather than as a review comment.
func TestCodesAreSortedAndUnique(t *testing.T) {
	if len(Codes) == 0 {
		t.Fatal("Codes is empty")
	}
	if !sort.StringsAreSorted(Codes) {
		for i := 1; i < len(Codes); i++ {
			if Codes[i-1] > Codes[i] {
				t.Fatalf("Codes is not sorted: %q comes before %q", Codes[i-1], Codes[i])
			}
		}
	}
	for i := 1; i < len(Codes); i++ {
		if Codes[i-1] == Codes[i] {
			t.Fatalf("duplicate code: %q", Codes[i])
		}
	}
	for _, c := range Codes {
		if Domain(c) == "" {
			t.Fatalf("code %q is not dotted; error-codes.md requires <domain>.<action-or-state>", c)
		}
	}
}

// TestEveryEmittedCodeIsRegistered is the reason this package exists: a typo at a call site used to compile,
// ship, and degrade to English msg in the UI. Walking the sources turns that into a failed build.
func TestEveryEmittedCodeIsRegistered(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(root); err != nil {
		t.Skipf("source tree not available at %s: %v", root, err)
	}

	firstSeen := map[string]string{}
	walkErr := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		text := string(raw)
		rel, _ := filepath.Rel(root, path)
		for _, m := range errCodePattern.FindAllStringSubmatch(text, -1) {
			if _, ok := firstSeen[m[1]]; !ok {
				firstSeen[m[1]] = rel
			}
		}
		for _, m := range rpcCodePattern.FindAllStringSubmatch(text, -1) {
			if _, ok := firstSeen[m[1]]; !ok {
				firstSeen[m[1]] = rel
			}
		}
		// ConfigError declares its code as a struct field, and "Code:" is too generic to match repo-wide.
		if filepath.Base(path) == "config_error.go" {
			for _, m := range cfgCodePattern.FindAllStringSubmatch(text, -1) {
				if _, ok := firstSeen[m[1]]; !ok {
					firstSeen[m[1]] = rel
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking the source tree: %v", walkErr)
	}
	if len(firstSeen) == 0 {
		t.Fatal("no error codes found; the patterns no longer match the call sites, so this test proves nothing")
	}

	var missing []string
	for code, where := range firstSeen {
		if IsRegistered(code) {
			continue
		}
		missing = append(missing, code+" (first in "+where+")")
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("%d code(s) emitted but not registered in errcodes.Codes:\n  %s\n"+
			"Add each one to Codes (sorted) and to desktop/src/locales/{en,zh-CN}/error.json.",
			len(missing), strings.Join(missing, "\n  "))
	}
}
