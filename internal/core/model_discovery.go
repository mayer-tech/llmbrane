package core

import (
	"context"
	"log"
	"time"

	"github.com/mayer-tech/llmbrane/internal/config"
)

// ModelDiscoverer is an optional outbound adapter capability.
type ModelDiscoverer interface {
	DiscoverModels(context.Context, config.Endpoint) ([]string, error)
}

type discoveryEntry struct {
	provider      string
	endpointIndex int
	endpoint      config.Endpoint
	interval      time.Duration
	lastAttempt   time.Time
}

func discoveryEntries(cfg *config.Config) []discoveryEntry {
	var entries []discoveryEntry
	for name, provider := range cfg.Providers {
		for i, endpoint := range provider.Endpoints {
			if endpoint.Auth == nil || (!endpoint.Auth.AutoDiscoverModels && endpoint.Auth.ModelDiscoveryInterval == "") {
				continue
			}
			interval, _ := time.ParseDuration(endpoint.Auth.ModelDiscoveryInterval)
			entries = append(entries, discoveryEntry{provider: name, endpointIndex: i, endpoint: endpoint, interval: interval})
		}
	}
	return entries
}

// InitializeModelDiscovery performs the initial discovery after adapters have been registered.
func (g *Gateway) InitializeModelDiscovery(ctx context.Context) {
	g.refreshDiscoveredModels(ctx, true)
}

func (g *Gateway) refreshDiscoveredModels(ctx context.Context, startup bool) {
	g.refreshMu.Lock()
	defer g.refreshMu.Unlock()
	for i := range g.discoveryEntries {
		entry := &g.discoveryEntries[i]
		if !startup && (entry.interval <= 0 || time.Since(entry.lastAttempt) < entry.interval) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		adapter, ok := g.adapters[entry.endpoint.API].(ModelDiscoverer)
		if !ok {
			entry.lastAttempt = time.Now()
			log.Printf("warning: model discovery for provider %q is not supported by adapter %q", entry.provider, entry.endpoint.API)
			continue
		}
		models, err := adapter.DiscoverModels(ctx, entry.endpoint)
		if ctx.Err() != nil {
			return
		}
		entry.lastAttempt = time.Now()
		if err != nil {
			log.Printf("warning: model discovery for provider %q failed: %v", entry.provider, err)
			continue
		}
		g.setDiscoveredModels(entry.provider, entry.endpointIndex, models)
	}
}
