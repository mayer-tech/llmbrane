package openairesponses

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/mayer-tech/llmbrane/internal/config"
	"github.com/mayer-tech/llmbrane/internal/outbound/retry"
)

type discoveryTestToken struct{}

func (discoveryTestToken) Token(context.Context) (string, error) { return "test-token", nil }

type discoveryTransport func(*http.Request) (*http.Response, error)

func (f discoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiscoverModels(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		status     int
		want       []string
		fail       bool
	}{
		{"catalog", `{"models":[{"slug":"gpt-one","visibility":"list"},{"slug":"gpt-one","visibility":"list"},{"slug":"hidden","visibility":"hide"},{"slug":"bad/name","visibility":"list"},{"slug":"gpt-two","visibility":"list"}]}`, 200, []string{"gpt-one", "gpt-two"}, false},
		{"empty", `{"models":[]}`, 200, nil, false},
		{"missing", `{"data":[]}`, 200, nil, true},
		{"null", `{"models":null}`, 200, nil, true},
		{"malformed", `{`, 200, nil, true},
		{"status", `{}`, 403, nil, true},
		{"oversized", strings.Repeat("x", maxDiscoveredModelsResponse+1), 200, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			transport := discoveryTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://api.openai.com/v1/models" || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("incorrect discovery request")
				}
				return &http.Response{StatusCode: tt.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tt.body)), Request: r}, nil
			})
			a := newAdapterWithTokenManagerFactory(0, transport, retry.DefaultPolicy, func(string) (tokenSource, error) { return discoveryTestToken{}, nil })
			got, err := a.DiscoverModels(context.Background(), config.Endpoint{Auth: &config.EndpointAuth{Type: "chatgpt", CredentialsFile: "test"}})
			if (err != nil) != tt.fail || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, error %v; want %v, failure %v", got, err, tt.want, tt.fail)
			}
		})
	}
}

func TestDiscoveryRejectsRedirect(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://other.example/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	_, err := fetchChatGPTModels(context.Background(), client, discoveryTestToken{})
	if err == nil || calls != 1 {
		t.Fatalf("redirect: error %v, calls %d", err, calls)
	}
}
