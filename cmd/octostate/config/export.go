package config

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/orang-gaboets/octostate/pkg/github"
	gitopsconfig "github.com/orang-gaboets/octostate/pkg/gitops/config"
)

// ExportConfigCmd creates the config export command.
func ExportConfigCmd() *cobra.Command {
	var configDir, format string

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the normalized desired-state configuration",
		Long: "Load and validate a local GitOps configuration directory exactly " +
			"like config validate, then write its normalized desired state as " +
			"deterministic JSON for caller-owned policy checks. The command is " +
			"offline: it uses no GitHub credentials and makes no requests.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Example: `
			octostate config export --config-dir ./config
			octostate config export --config-dir ./config --format json > desired.json`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "json" {
				return fmt.Errorf("unsupported --format %q: only json is supported", format)
			}
			cfg, report, err := loadValidConfig(configDir)
			if err != nil {
				enc := json.NewEncoder(cmd.ErrOrStderr())
				enc.SetIndent("", "  ")
				if printErr := enc.Encode(report); printErr != nil {
					return fmt.Errorf("write validation report: %w", printErr)
				}
				return err
			}
			out, err := gitopsconfig.ExportJSON(cfg)
			if err != nil {
				return err
			}
			if _, err := cmd.OutOrStdout().Write(out); err != nil {
				return fmt.Errorf("write export: %w", err)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configDir, "config-dir", "", "Path to the config directory containing organization.yaml")
	cmd.Flags().StringVar(&format, "format", "json", "Output format (only json is supported)")
	github.MarkRequiredFlags(cmd, "config-dir")

	return cmd
}
