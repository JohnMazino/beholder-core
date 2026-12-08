// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

var tokensRevokeAllYes bool

var tokensCmd = &cobra.Command{
	Use:   "tokens",
	Short: "List and revoke paired device tokens",
}

var tokensListCmd = &cobra.Command{
	Use:   "list",
	Short: "List paired devices",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		store, err := openState(cfg)
		if err != nil {
			return err
		}
		tokens, err := store.ListTokens()
		if err != nil {
			return err
		}
		if len(tokens) == 0 {
			fmt.Println("No paired devices.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tDEVICE\tCREATED\tEXPIRES\tTOKEN")
		for _, token := range tokens {
			expires := "never"
			if token.ExpiresAt != nil {
				if time.Now().After(*token.ExpiresAt) {
					expires = "expired " + token.ExpiresAt.Local().Format("2006-01-02 15:04")
				} else {
					expires = token.ExpiresAt.Local().Format("2006-01-02 15:04")
				}
			}
			prefix := token.Token
			if len(prefix) > 8 {
				prefix = prefix[:8] + "..."
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				token.ID, token.Device,
				token.Created.Local().Format("2006-01-02 15:04"),
				expires, prefix)
		}
		return w.Flush()
	},
}

var tokensRevokeCmd = &cobra.Command{
	Use:   "revoke <id>",
	Short: "Revoke one device token",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		store, err := openState(cfg)
		if err != nil {
			return err
		}
		if err := store.RevokeToken(args[0]); err != nil {
			return err
		}
		fmt.Printf("Revoked token %s\n", args[0])
		return nil
	},
}

var tokensRevokeAllCmd = &cobra.Command{
	Use:   "revoke-all",
	Short: "Revoke every paired device token",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if !tokensRevokeAllYes {
			return fmt.Errorf("refusing to revoke all tokens without --yes")
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		store, err := openState(cfg)
		if err != nil {
			return err
		}
		if err := store.RevokeAllTokens(); err != nil {
			return err
		}
		fmt.Println("Revoked all device tokens.")
		return nil
	},
}

func init() {
	tokensRevokeAllCmd.Flags().BoolVar(&tokensRevokeAllYes, "yes", false, "confirm revoking all tokens")
	tokensCmd.AddCommand(tokensListCmd, tokensRevokeCmd, tokensRevokeAllCmd)
	rootCmd.AddCommand(tokensCmd)
}
