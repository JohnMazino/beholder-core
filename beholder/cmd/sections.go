// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

type sectionDef struct {
	use   string
	short string
	key   string
}

var sectionDefs = []sectionDef{
	{use: "cpu", short: "Print CPU metrics", key: "cpu"},
	{use: "memory", short: "Print memory metrics", key: "memory"},
	{use: "disk", short: "Print disk metrics", key: "disk"},
	{use: "io", short: "Print disk I/O metrics", key: "io"},
	{use: "net", short: "Print network metrics", key: "network"},
	{use: "gpu", short: "Print GPU metrics", key: "gpu"},
	{use: "docker", short: "Print Docker container metrics", key: "docker"},
	{use: "processes", short: "Print top processes", key: "processes"},
	{use: "services", short: "Print failed systemd services", key: "services"},
	{use: "sensors", short: "Print fans and power supplies", key: "sensors"},
	{use: "storage", short: "Print RAID/ZFS/SMART health", key: "storage"},
}

func init() {
	for _, def := range sectionDefs {
		def := def
		rootCmd.AddCommand(&cobra.Command{
			Use:   def.use,
			Short: def.short,
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return runSection(def.key)
			},
		})
	}
}

func runSection(key string) error {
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	snapshot := newCollector(cfg).Collect(ctx, identity)
	fmt.Print(renderSection(snapshot, key))
	return nil
}
