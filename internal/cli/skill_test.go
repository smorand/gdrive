package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setUserSkillDir points userSkillDir() at a temp dir via XDG_CONFIG_HOME and
// returns the resolved ~/.config/gdrive path inside it.
func setUserSkillDir(t *testing.T) string {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	return filepath.Join(xdg, userSkillDirName)
}

func TestLoadUserSkillFiles_Empty(t *testing.T) {
	setUserSkillDir(t) // dir does not exist yet
	got, err := loadUserSkillFiles()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty output for missing dir, got %q", got)
	}
}

func TestLoadUserSkillFiles_SortedAndHeaded(t *testing.T) {
	dir := setUserSkillDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Write out of alphabetical order; also a non-md file that must be ignored.
	writeFile(t, filepath.Join(dir, "zeta.md"), "Z content")
	writeFile(t, filepath.Join(dir, "alpha.md"), "A content")
	writeFile(t, filepath.Join(dir, "ignore.txt"), "should not appear")

	got, err := loadUserSkillFiles()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "# User knowledge (from "+dir+")") {
		t.Fatalf("missing user knowledge header in:\n%s", got)
	}
	if !strings.Contains(got, "## alpha.md") || !strings.Contains(got, "## zeta.md") {
		t.Fatalf("missing per-file headings in:\n%s", got)
	}
	if strings.Contains(got, "should not appear") {
		t.Fatalf("non-md file leaked into output:\n%s", got)
	}
	if i, j := strings.Index(got, "## alpha.md"), strings.Index(got, "## zeta.md"); i > j {
		t.Fatalf("files not sorted: alpha at %d, zeta at %d", i, j)
	}
}

func TestSkillLearn_CreatesAndAppends(t *testing.T) {
	dir := setUserSkillDir(t)

	run := func(rule string) error {
		cmd := skillLearnCmd()
		cmd.SetArgs([]string{"--rule", rule})
		cmd.SetOut(new(strings.Builder))
		cmd.SetErr(new(strings.Builder))
		return cmd.Execute()
	}

	if err := run("first rule"); err != nil {
		t.Fatalf("first learn: %v", err)
	}
	if err := run("second rule"); err != nil {
		t.Fatalf("second learn: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, learnFileName))
	if err != nil {
		t.Fatalf("read learn file: %v", err)
	}
	s := string(data)
	if strings.Count(s, "# gdrive - user-taught rules") != 1 {
		t.Fatalf("heading should appear exactly once:\n%s", s)
	}
	if !strings.Contains(s, "first rule") || !strings.Contains(s, "second rule") {
		t.Fatalf("rules not persisted:\n%s", s)
	}
}

func TestSkillLearn_RejectsEmptyRule(t *testing.T) {
	setUserSkillDir(t)
	cmd := skillLearnCmd()
	cmd.SetArgs([]string{"--rule", "   "})
	cmd.SetOut(new(strings.Builder))
	cmd.SetErr(new(strings.Builder))
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for empty rule, got nil")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
