// SPDX-License-Identifier: MIT

package cmd

import (
	"os"

	"beholder-core/beholder/internal/buildinfo"
	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/metrics"
	"beholder-core/beholder/internal/state"
)

func loadConfig() (config.Config, error) {
	return config.Load(cfgFile)
}

func openState(cfg config.Config) (*state.Store, error) {
	return state.Open(cfg.Server.StateDir)
}

func localIdentity(store *state.Store) (metrics.ServerInfo, error) {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	server, err := store.LoadOrCreateServer(hostname)
	if err != nil {
		return metrics.ServerInfo{}, err
	}
	return metrics.ServerInfo{
		ID:      server.ID,
		Name:    server.Name,
		Version: buildinfo.Version,
	}, nil
}

func newCollector(cfg config.Config) *metrics.Collector {
	return metrics.NewCollector(metrics.Options{
		DockerSocket:    cfg.Server.DockerSocket,
		Thresholds:      cfg.Thresholds,
		DockerInterval:  cfg.Collection.DockerInterval.Std(),
		GPUInterval:     cfg.Collection.GPUInterval.Std(),
		ProcessInterval: cfg.Collection.ProcessInterval.Std(),
		ServiceInterval: cfg.Collection.ServiceInterval.Std(),
		SMARTInterval:   cfg.Collection.SMARTInterval.Std(),
		TopProcesses:    cfg.Collection.TopProcesses,
		CollectServices: cfg.Collection.CollectServices,
	})
}
