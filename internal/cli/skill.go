package cli

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed skill.md
var skillContent string

// userSkillDirName is the per-user directory holding additional, user-dependent
// knowledge files that are appended to the embedded skill on every `gdrive skill`
// invocation. Mirrors the pattern used by `email-manager skill`.
const userSkillDirName = "gdrive"

// learnFileName is the default file where `gdrive skill learn --rule` appends
// user-taught rules inside the user skill directory.
const learnFileName = "regles.md"

// userSkillDir returns the absolute path to ~/.config/gdrive (honoring
// XDG_CONFIG_HOME when set). It does not create the directory.
func userSkillDir() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, userSkillDirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", userSkillDirName), nil
}

// loadUserSkillFiles reads every *.md file in ~/.config/gdrive (sorted by name)
// and returns a markdown section concatenating them, each under a `## <filename>`
// heading. Returns an empty string when the directory does not exist or holds no
// markdown files. Non-fatal errors (unreadable dir) yield an empty string.
func loadUserSkillFiles() (string, error) {
	dir, err := userSkillDir()
	if err != nil {
		return "", err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read user skill dir %s: %w", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	sort.Strings(names)

	var b strings.Builder
	fmt.Fprintf(&b, "\n\n---\n\n# User knowledge (from %s)\n", dir)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("read user skill file %s: %w", name, err)
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s", name, strings.TrimRight(string(data), "\n"))
		b.WriteString("\n")
	}
	return b.String(), nil
}

// SkillCmd returns the skill command. It prints the embedded skill markdown
// (the canonical AI-agent guide for the gdrive CLI and MCP server) to stdout,
// followed by any user-dependent knowledge files found in ~/.config/gdrive.
func SkillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "Print the gdrive skill (AI agent guide) to stdout",
		Long: `Print the gdrive skill — the canonical guide for AI agents on how to
use the gdrive CLI and MCP server. The output is markdown with YAML
frontmatter (name, description) and is the single source of truth for
AI consumers; it is regenerated from the binary, so it always matches
the installed version.

Any *.md files present in ~/.config/gdrive (honoring XDG_CONFIG_HOME) are
appended to the output under a "User knowledge" section, so the agent picks
up user-dependent context (favorite folders, conventions, learned rules).
Use "gdrive skill learn --rule ..." to persist a rule into that directory.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprint(out, skillContent); err != nil {
				return fmt.Errorf("write skill: %w", err)
			}
			user, err := loadUserSkillFiles()
			if err != nil {
				return err
			}
			if user != "" {
				if _, err := fmt.Fprint(out, user); err != nil {
					return fmt.Errorf("write user skill: %w", err)
				}
			}
			return nil
		},
	}
	cmd.AddCommand(skillLearnCmd())
	return cmd
}

// skillLearnCmd returns the `skill learn` subcommand, which appends a
// user-taught rule to ~/.config/gdrive/regles.md (creating the dir/file as
// needed) so it is included in future `gdrive skill` output.
func skillLearnCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "learn",
		Short: "Persist a user-taught rule appended to future `gdrive skill` output",
		Long: `Append a rule (favorite folder, naming convention, workflow, etc.) to
` + "`~/.config/gdrive/" + learnFileName + "`" + ` so it is automatically included in
future "gdrive skill" output. The directory and file are created on demand.

Always confirm the exact rule wording with the user before running this.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rule, err := cmd.Flags().GetString("rule")
			if err != nil {
				return err
			}
			rule = strings.TrimSpace(rule)
			if rule == "" {
				return fmt.Errorf("--rule is required and must not be empty")
			}

			dir, err := userSkillDir()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create user skill dir %s: %w", dir, err)
			}

			path := filepath.Join(dir, learnFileName)
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return fmt.Errorf("open %s: %w", path, err)
			}
			defer f.Close()

			// Seed a heading when the file is newly created / empty.
			if info, statErr := f.Stat(); statErr == nil && info.Size() == 0 {
				if _, err := fmt.Fprintf(f, "# gdrive - user-taught rules\n"); err != nil {
					return fmt.Errorf("write %s: %w", path, err)
				}
			}

			line := fmt.Sprintf("\n- [%s] %s\n", time.Now().Format("2006-01-02 15:04"), rule)
			if _, err := fmt.Fprint(f, line); err != nil {
				return fmt.Errorf("write %s: %w", path, err)
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Rule saved to %s\n", path)
			return nil
		},
	}
	cmd.Flags().String("rule", "", "Rule text to append (required)")
	return cmd
}
