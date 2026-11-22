package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mayer-tech/llmbrane/internal/config"
	"github.com/mayer-tech/llmbrane/internal/core"
)

type modelDiscoveryTestAdapter struct {
	core.OutboundAdapter
	fetch func(context.Context, config.Endpoint) ([]string, error)
}

func (a modelDiscoveryTestAdapter) DiscoverModels(ctx context.Context, ep config.Endpoint) ([]string, error) {
	return a.fetch(ctx, ep)
}

func TestConcurrentModelListRefresh(t *testing.T) {
	cfg := &config.Config{Providers: map[string]config.Provider{"p": {Endpoints: []config.Endpoint{{API: "test", Auth: &config.EndpointAuth{Type: "chatgpt", ModelDiscoveryInterval: "2h"}}}}}}
	gateway := core.NewGateway(cfg)
	calls := 0
	gateway.RegisterOutboundAdapter("test", modelDiscoveryTestAdapter{fetch: func(context.Context, config.Endpoint) ([]string, error) {
		calls++
		return []string{"new"}, nil
	}})
	mux := http.NewServeMux()
	registerModelsRoute(mux, gateway, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "p/new") {
				t.Errorf("unexpected response: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("concurrent requests triggered %d discoveries", calls)
	}
}
