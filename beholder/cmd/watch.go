// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

var (
	watchJSON     bool
	watchInterval time.Duration
)

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Continuously render metrics in the terminal",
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
		identity, err := localIdentity(store)
		if err != nil {
			return err
		}

		interval := cfg.Collection.Interval.Std()
		if watchInterval > 0 {
			interval = watchInterval
		}

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		collector := newCollector(cfg)
		for {
			tickCtx, cancel := context.WithTimeout(ctx, collectTimeout(interval))
			snapshot := collector.Collect(tickCtx, identity)
			cancel()

			if watchJSON {
				if err := json.NewEncoder(os.Stdout).Encode(snapshot); err != nil {
					return err
				}
			} else {
				fmt.Print("\033[H\033[2J")
				fmt.Print(renderSnapshot(snapshot))
			}

			select {
			case <-ctx.Done():
				return nil
			case <-time.After(interval):
			}
		}
	},
}

func init() {
	watchCmd.Flags().BoolVar(&watchJSON, "json", false, "print one JSON snapshot per line")
	watchCmd.Flags().DurationVar(&watchInterval, "interval", 0, "refresh interval (default from config)")
	rootCmd.AddCommand(watchCmd)
}
