package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mayer-tech/llmbrane/internal/config"
)

func TestModelDiscoveryRefresh(t *testing.T) {
	cfg := &config.Config{Providers: map[string]config.Provider{"p": {Endpoints: []config.Endpoint{{
		API: "test", Auth: &config.EndpointAuth{ModelDiscoveryInterval: "2h"},
		Models: map[string]config.ModelConf{"explicit": {Target: "custom"}},
	}}}}}
	gateway := NewGateway(cfg)
	calls := 0
	gateway.RegisterOutboundAdapter("test", discoveryTestAdapter{fetch: func(context.Context, config.Endpoint) ([]string, error) {
		calls++
		switch calls {
		case 1:
			return []string{"old", "explicit"}, nil
		case 2:
			return nil, errors.New("offline")
		default:
			return []string{"new"}, nil
		}
	}})
	gateway.InitializeModelDiscovery(context.Background())
	gateway.ConfiguredModels(context.Background())
	if calls != 1 {
		t.Fatalf("fresh list caused %d calls", calls)
	}
	if route, err := gateway.ResolveRoute("p/explicit"); err != nil || route.Model != "custom" {
		t.Fatalf("explicit model: %v, %v", route, err)
	}
	gateway.discoveryEntries[0].lastAttempt = time.Now().Add(-3 * time.Hour)
	gateway.ConfiguredModels(context.Background())
	gateway.ConfiguredModels(context.Background())
	if calls != 2 {
		t.Fatalf("failed refresh was not throttled: %d", calls)
	}
	if _, err := gateway.ResolveRoute("p/old"); err != nil {
		t.Fatal("failed refresh removed previous model")
	}
	gateway.discoveryEntries[0].lastAttempt = time.Now().Add(-3 * time.Hour)
	gateway.ConfiguredModels(context.Background())
	if _, err := gateway.ResolveRoute("p/old"); err == nil {
		t.Fatal("removed model still routable")
	}
	if _, err := gateway.ResolveRoute("p/new"); err != nil {
		t.Fatal("new model not routable:", err)
	}
}

func TestConcurrentModelDiscovery(t *testing.T) {
	cfg := &config.Config{Providers: map[string]config.Provider{"p": {Endpoints: []config.Endpoint{{API: "test", Auth: &config.EndpointAuth{ModelDiscoveryInterval: "2h"}}}}}}
	gateway := NewGateway(cfg)
	calls := 0
	gateway.RegisterOutboundAdapter("test", discoveryTestAdapter{fetch: func(context.Context, config.Endpoint) ([]string, error) {
		calls++
		return []string{"new"}, nil
	}})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			models := gateway.ConfiguredModels(context.Background())
			if len(models) != 1 || models[0] != "p/new" {
				t.Errorf("unexpected models: %v", models)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("concurrent requests triggered %d discoveries", calls)
	}
}

func TestStartupOnlyDiscovery(t *testing.T) {
	cfg := &config.Config{Providers: map[string]config.Provider{"p": {Endpoints: []config.Endpoint{{API: "test", Auth: &config.EndpointAuth{AutoDiscoverModels: true}}}}}}
	gateway := NewGateway(cfg)
	calls := 0
	gateway.RegisterOutboundAdapter("test", discoveryTestAdapter{fetch: func(context.Context, config.Endpoint) ([]string, error) { calls++; return []string{"model"}, nil }})
	gateway.InitializeModelDiscovery(context.Background())
	gateway.ConfiguredModels(context.Background())
	if calls != 1 {
		t.Fatalf("startup-only discovery called %d times", calls)
	}
}
