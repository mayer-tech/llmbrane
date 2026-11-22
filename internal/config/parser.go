package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mayer-tech/llmbrane/internal/canonical"
)

var envVarRegex = regexp.MustCompile(`\$\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// Load reads a YAML configuration file, interpolates environment variables,
// and validates the structure.
func Load(filepath string) (*Config, error) {
	data, err := os.ReadFile(filepath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	if err := interpolateNode(&root); err != nil {
		return nil, err
	}

	var cfg Config
	if err := root.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("failed to decode config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	return &cfg, nil
}

// interpolateNode recursively replaces ${VAR} with environment variables.
func interpolateNode(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var missingEnvErr error
		node.Value = envVarRegex.ReplaceAllStringFunc(node.Value, func(m string) string {
			varName := m[2 : len(m)-1]
			val, exists := os.LookupEnv(varName)
			if !exists {
				missingEnvErr = fmt.Errorf("missing environment variable: %s", varName)
				return m
			}
			return val
		})
		if missingEnvErr != nil {
			return missingEnvErr
		}
	}

	for _, child := range node.Content {
		if err := interpolateNode(child); err != nil {
			return err
		}
	}

	return nil
}

// Validate checks for structural correctness of the configuration.
func (c *Config) Validate() error {
	for aName, alias := range c.Aliases {
		if len(strings.Split(alias.Target, "/")) != 2 {
			return fmt.Errorf("alias %q has invalid target %q (expected provider/model)", aName, alias.Target)
		}
		if alias.DefaultReasoningEffort != "" && !canonical.IsValidReasoningEffort(alias.DefaultReasoningEffort) {
			return fmt.Errorf("alias %q has invalid default_reasoning_effort %q (valid: %v)",
				aName, alias.DefaultReasoningEffort, canonical.ValidReasoningEfforts)
		}
	}
	if c.Retry != nil {
		r := c.Retry
		if r.MaxRetries != nil && *r.MaxRetries < 0 {
			return fmt.Errorf("retry.max_retries must not be negative")
		}
		for name, value := range map[string]string{
			"base_delay": r.BaseDelay,
			"jitter":     r.Jitter,
			"max_delay":  r.MaxDelay,
		} {
			if value == "" {
				continue
			}
			d, err := time.ParseDuration(value)
			if err != nil || d < 0 {
				return fmt.Errorf("retry.%s has invalid duration %q", name, value)
			}
		}
	}
	for pName, p := range c.Providers {
		autoDiscoverCount := 0
		for _, ep := range p.Endpoints {
			if ep.Auth != nil && (ep.Auth.AutoDiscoverModels || ep.Auth.ModelDiscoveryInterval != "") {
				autoDiscoverCount++
			}
		}
		if autoDiscoverCount > 1 {
			return fmt.Errorf("provider %q may enable model discovery on at most one endpoint", pName)
		}
		for i, ep := range p.Endpoints {
			if ep.URL == "" {
				return fmt.Errorf("provider %q endpoint %d is missing URL", pName, i)
			}
			if _, err := url.Parse(ep.URL); err != nil {
				return fmt.Errorf("provider %q endpoint %d has invalid URL %q: %w", pName, i, ep.URL, err)
			}
			if ep.API == "" {
				return fmt.Errorf("provider %q endpoint %d is missing API definition", pName, i)
			}
			if ep.Auth != nil {
				if ep.Auth.ModelDiscoveryInterval != "" {
					d, err := time.ParseDuration(ep.Auth.ModelDiscoveryInterval)
					if err != nil || d <= 0 {
						return fmt.Errorf("provider %q endpoint %d has invalid auth.model_discovery_interval %q", pName, i, ep.Auth.ModelDiscoveryInterval)
					}
				}
				if ep.Auth.Type != "chatgpt" {
					return fmt.Errorf("provider %q endpoint %d has unsupported auth.type %q", pName, i, ep.Auth.Type)
				}
				if ep.API != "openai-responses" {
					return fmt.Errorf("provider %q endpoint %d chatgpt auth requires openai-responses", pName, i)
				}
				if strings.TrimSpace(ep.Auth.CredentialsFile) == "" {
					return fmt.Errorf("provider %q endpoint %d is missing auth.credentials_file", pName, i)
				}
				for name := range ep.Headers {
					if strings.EqualFold(name, "Authorization") {
						return fmt.Errorf("provider %q endpoint %d cannot combine auth with an Authorization header", pName, i)
					}
				}
			}
			if ep.API == "anthropic-messages" {
				if err := validateAnthropicExtensions(ep.Extensions); err != nil {
					return fmt.Errorf("provider %q endpoint %d: %w", pName, i, err)
				}
			}
			for mName, mConf := range ep.Models {
				if mConf.DefaultReasoningEffort != "" && !canonical.IsValidReasoningEffort(mConf.DefaultReasoningEffort) {
					return fmt.Errorf("provider %q endpoint %d model %q has invalid default_reasoning_effort %q (valid: %v)",
						pName, i, mName, mConf.DefaultReasoningEffort, canonical.ValidReasoningEfforts)
				}
				if mConf.DefaultMaxOutputTokens != nil && *mConf.DefaultMaxOutputTokens <= 0 {
					return fmt.Errorf("provider %q endpoint %d model %q default_max_output_tokens must be positive", pName, i, mName)
				}
			}
			if ep.RateLimit != nil {
				rl := ep.RateLimit
				if rl.TokensPerMinute < 0 {
					return fmt.Errorf("provider %q endpoint %d has negative rate_limit.tokens_per_minute", pName, i)
				}
				if rl.Utilization < 0 || rl.Utilization > 1 {
					return fmt.Errorf("provider %q endpoint %d has invalid rate_limit.utilization", pName, i)
				}
				if rl.OutputReservationTokens < 0 {
					return fmt.Errorf("provider %q endpoint %d has negative rate_limit.output_reservation_tokens", pName, i)
				}
				if rl.QueueTimeout != "" {
					d, err := time.ParseDuration(rl.QueueTimeout)
					if err != nil || d < 0 {
						return fmt.Errorf("provider %q endpoint %d has invalid rate_limit.queue_timeout %q", pName, i, rl.QueueTimeout)
					}
				}
			}
		}
	}
	return nil
}

func validateAnthropicExtensions(extensions map[string]any) error {
	if raw, ok := extensions["omit_params"]; ok {
		validate := func(value any) error {
			param, valid := value.(string)
			if !valid || (param != "temperature" && param != "top_p") {
				return fmt.Errorf("invalid omit_params entry %v (valid: temperature, top_p)", value)
			}
			return nil
		}
		switch params := raw.(type) {
		case []string:
			for _, param := range params {
				if err := validate(param); err != nil {
					return err
				}
			}
		case []any:
			for _, param := range params {
				if err := validate(param); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("omit_params must be a list of strings")
		}
	}
	if raw, ok := extensions["thinking_mode"]; ok {
		mode, valid := raw.(string)
		if !valid || (mode != "adaptive" && mode != "budget") {
			return fmt.Errorf("thinking_mode must be adaptive or budget")
		}
	}
	if raw, ok := extensions["reasoning_effort_mapping"]; ok {
		validate := func(key string, value any) error {
			effort, valid := value.(string)
			if !canonical.IsValidReasoningEffort(key) || !valid || !canonical.IsValidReasoningEffort(effort) {
				return fmt.Errorf("invalid reasoning_effort_mapping entry %q: %v", key, value)
			}
			return nil
		}
		switch mapping := raw.(type) {
		case map[string]any:
			for key, value := range mapping {
				if err := validate(key, value); err != nil {
					return err
				}
			}
		case map[string]string:
			for key, value := range mapping {
				if err := validate(key, value); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("reasoning_effort_mapping must be a mapping")
		}
	}
	return nil
}
