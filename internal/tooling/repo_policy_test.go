package tooling_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %s missing go.mod: %v", root, err)
	}
	return root
}

// TestMigrationPrefixesUnique rejects new duplicate numeric prefixes in
// internal/storage/migrations. The historical 057 pair is already applied.
func TestMigrationPrefixesUnique(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "internal/storage/migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]string)
	historical057 := map[string]bool{
		"057_product_category_path.sql": true,
		"057_read_window_coverage.sql":  true,
	}
	prefixRe := regexp.MustCompile(`^([0-9]+)_.*\.sql$`)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		m := prefixRe.FindStringSubmatch(entry.Name())
		if m == nil {
			t.Errorf("migration %q does not match NNN_name.sql", entry.Name())
			continue
		}
		prefix := m[1]
		if prev, ok := seen[prefix]; ok {
			if prefix == "057" && historical057[prev] && historical057[entry.Name()] {
				continue
			}
			t.Errorf("duplicate migration prefix %s: %s and %s", prefix, prev, entry.Name())
		}
		seen[prefix] = entry.Name()
	}
}

// TestXERJConfigParity enforces that committed agent MCP configs disable
// outbound XERJ feedback and hide memory/brain/feedback tools where supported.
func TestXERJConfigParity(t *testing.T) {
	root := repoRoot(t)
	hiddenTools := []string{
		"xerj_memory_store",
		"xerj_memory_recall",
		"xerj_brain_ego",
		"xerj_brain_link",
		"xerj_brain_unlink",
		"xerj_brain_overview",
		"xerj_field_report",
		"xerj_corpus_feedback",
	}

	codex, err := os.ReadFile(filepath.Join(root, ".codex/config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range append([]string{"--disable-feedback", `XERJ_DISABLE_FEEDBACK = "true"`}, hiddenTools...) {
		if !strings.Contains(string(codex), want) {
			t.Errorf(".codex/config.toml missing %q", want)
		}
	}

	mcpJSON, err := os.ReadFile(filepath.Join(root, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--disable-feedback", `"XERJ_DISABLE_FEEDBACK": "true"`} {
		if !strings.Contains(string(mcpJSON), want) {
			t.Errorf(".mcp.json missing %q", want)
		}
	}

	opencodeBytes, err := os.ReadFile(filepath.Join(root, "opencode.json"))
	if err != nil {
		t.Fatal(err)
	}
	var oc struct {
		MCP map[string]struct {
			Command     []string          `json:"command"`
			Environment map[string]string `json:"environment"`
		} `json:"mcp"`
		Tools map[string]bool `json:"tools"`
	}
	if err := json.Unmarshal(opencodeBytes, &oc); err != nil {
		t.Fatalf("parse opencode.json: %v", err)
	}
	xerjCfg, ok := oc.MCP["xerj"]
	if !ok {
		t.Fatal("opencode.json missing mcp.xerj")
	}
	if !strings.Contains(strings.Join(xerjCfg.Command, " "), "--disable-feedback") {
		t.Error("opencode.json mcp.xerj command missing --disable-feedback")
	}
	if xerjCfg.Environment["XERJ_DISABLE_FEEDBACK"] != "true" {
		t.Error("opencode.json mcp.xerj missing XERJ_DISABLE_FEEDBACK=true")
	}
	for _, tool := range hiddenTools {
		disabled, present := oc.Tools[tool]
		if !present || disabled {
			t.Errorf("opencode.json must disable %q (tools[%q] = false)", tool, tool)
		}
	}
}

// TestAgentTrackingIntegrity checks decision/proposal index completeness and
// issue header status enums whenever those files exist in the repository.
func TestAgentTrackingIntegrity(t *testing.T) {
	root := repoRoot(t)

	checkIndex := func(logRel, indexRel string, idRe *regexp.Regexp) {
		logBytes, err := os.ReadFile(filepath.Join(root, logRel))
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		idxBytes, err := os.ReadFile(filepath.Join(root, indexRel))
		if err != nil {
			t.Fatalf("%s exists without %s: %v", logRel, indexRel, err)
		}
		idxText := string(idxBytes)
		for _, m := range idRe.FindAllStringSubmatch(string(logBytes), -1) {
			if !strings.Contains(idxText, m[1]) {
				t.Errorf("%s entry %s is missing from %s", logRel, m[1], indexRel)
			}
		}
	}
	checkIndex(".agents/DECISIONS.md", ".agents/DECISIONS-INDEX.md", regexp.MustCompile(`(?m)^## (D\d{4})\b`))
	checkIndex(".agents/PROPOSALS.md", ".agents/PROPOSALS-INDEX.md", regexp.MustCompile(`(?m)^## (P\d{4}-\d+)\b`))

	issuesDir := filepath.Join(root, ".agents/work/issues")
	entries, err := os.ReadDir(issuesDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	validStatuses := map[string]bool{"open": true, "in-progress": true, "done": true, "blocked": true, "dropped": true}
	issueFileRe := regexp.MustCompile(`^\d{4}-.+\.md$`)
	statusRe := regexp.MustCompile(`(?m)^(?:- )?status:\s*(\S+)\s*$`)
	for _, entry := range entries {
		if entry.IsDir() || !issueFileRe.MatchString(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(issuesDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		m := statusRe.FindStringSubmatch(string(data))
		if m == nil {
			t.Errorf("issue %s missing status header", entry.Name())
			continue
		}
		if !validStatuses[m[1]] {
			t.Errorf("issue %s has invalid status %q", entry.Name(), m[1])
		}
	}
}

// TestNoTrackedScratchOrTaskFiles prevents agent checklist/scratch files
// (.agents/TASKS.md, .agents/scratch/) from leaking into version control.
func TestNoTrackedScratchOrTaskFiles(t *testing.T) {
	root := repoRoot(t)
	ignore, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(ignore)
	for _, want := range []string{"/.agents/TASKS.md", "/.agents/scratch/"} {
		if !strings.Contains(text, want) {
			t.Errorf(".gitignore must ignore %s", want)
		}
	}
}
