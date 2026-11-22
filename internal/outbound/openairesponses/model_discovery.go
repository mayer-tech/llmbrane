package openairesponses

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mayer-tech/llmbrane/internal/config"
)

const maxDiscoveredModelsResponse = 4 << 20

var modelSlugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

// DiscoverModels retrieves the visible ChatGPT subscription model catalog.
func (a *Adapter) DiscoverModels(ctx context.Context, endpoint config.Endpoint) ([]string, error) {
	if endpoint.Auth == nil || endpoint.Auth.Type != "chatgpt" || strings.TrimSpace(endpoint.Auth.CredentialsFile) == "" {
		return nil, fmt.Errorf("unsupported model discovery authentication")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	manager, err := a.tokenFactory(endpoint.Auth.CredentialsFile)
	if err != nil || manager == nil {
		return nil, fmt.Errorf("could not initialize ChatGPT credentials")
	}
	return fetchChatGPTModels(ctx, a.client, manager)
}

func fetchChatGPTModels(ctx context.Context, client *http.Client, tokens tokenSource) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	token, err := tokens.Token(ctx)
	if err != nil || strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("could not obtain credentials")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.openai.com/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("could not create model discovery request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	cl := *client
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model discovery request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model discovery returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveredModelsResponse+1))
	if err != nil || len(body) > maxDiscoveredModelsResponse {
		return nil, fmt.Errorf("invalid or oversized model discovery response")
	}
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, fmt.Errorf("invalid model discovery response")
	}
	if catalog.Models == nil {
		return nil, fmt.Errorf("invalid model discovery response: missing models array")
	}
	seen := map[string]bool{}
	var slugs []string
	for _, model := range catalog.Models {
		if model.Visibility == "list" && modelSlugPattern.MatchString(model.Slug) && !seen[model.Slug] {
			seen[model.Slug] = true
			slugs = append(slugs, model.Slug)
		}
	}
	return slugs, nil
}
