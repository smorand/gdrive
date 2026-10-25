package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"gdrive/internal/auth"
	"gdrive/internal/translate"
)

// TranslateCmd translates the text of a Google Slides presentation in place.
func TranslateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "translate ID_OR_URL LANG",
		Short: "Translate all text of a Google Slides presentation in place",
		Long: `Translate every text element (shapes, tables, groups) of a Google Slides
presentation into LANG (e.g. fr, en, es, de). Only text content changes;
layout, styles, notes and masters are untouched. Source language is auto-detected.

Examples:
  gdrive translate 1AbC... fr
  gdrive translate https://docs.google.com/presentation/d/1AbC.../edit en`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			srv, err := auth.GetAuthenticatedSlidesService(cmd.Context(), globalConfig)
			if err != nil {
				return fmt.Errorf("authentication error: %w", err)
			}
			n, err := translate.Presentation(cmd.Context(), srv, translate.ExtractID(args[0]), args[1], translate.LLM)
			if err != nil {
				return err
			}
			fmt.Printf("Translated %d text runs to %s\n", n, args[1])
			return nil
		},
	}
}
