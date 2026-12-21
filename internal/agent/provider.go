package agent

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
)

// provider is a model API the agent can use. Exactly one is active, chosen
// by agent.provider in the config. Its key, and optionally its model and base
// URL, come from the provider's environment variables.
type provider struct {
	label                     string
	keyEnv, modelEnv, baseEnv string
	defaultModel              string
	build                     func(key, model, base, instructions string) model
}

var providers = map[string]provider{
	"openai": {
		label: "OpenAI", keyEnv: "OPENAI_API_KEY", modelEnv: "OPENAI_MODEL", baseEnv: "OPENAI_BASE_URL",
		defaultModel: defaultOpenAIModel,
		build: func(key, model, base, instructions string) model {
			return &openAIModel{key: key, model: model, endpoint: responsesEndpoint(base), instructions: instructions, http: modelClient()}
		},
	},
	"anthropic": {
		label: "Anthropic", keyEnv: "ANTHROPIC_API_KEY", modelEnv: "ANTHROPIC_MODEL", baseEnv: "ANTHROPIC_BASE_URL",
		defaultModel: defaultAnthropicModel,
		build: func(key, model, base, instructions string) model {
			return &anthropicModel{key: key, model: model, endpoint: messagesEndpoint(base), instructions: instructions, http: modelClient()}
		},
	},
}

func providerNames() string {
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, " or ")
}

func modelClient() *http.Client { return &http.Client{CheckRedirect: rejectRedirect} }

// firstSet returns the first non-empty value: an explicit option, then the
// environment variable, then the fallback.
func firstSet(option, env, fallback string) string {
	if value := strings.TrimSpace(option); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv(env)); value != "" {
		return value
	}
	return fallback
}

// providerError is a model API's refusal, in terms the user can act on.
type providerError struct {
	provider, modelEnv string
	status             int
	code               string
	model              string
}

func (e *providerError) Error() string {
	if e.code != "" {
		return fmt.Sprintf("%s returned HTTP %d (%s) for %q", e.provider, e.status, e.code, e.model)
	}
	return fmt.Sprintf("%s returned HTTP %d", e.provider, e.status)
}

func (e *providerError) turnError() (int, string) {
	switch {
	case e.code == "model_not_found" || e.code == "not_found_error" || e.status == http.StatusNotFound && e.code == "":
		return http.StatusBadGateway, e.provider + " could not access " + e.model + ". Set agent.model in config.yaml, or " + e.modelEnv +
			", to a model your API account can use and restart my-home."
	case e.status == http.StatusUnauthorized || e.status == http.StatusForbidden:
		return http.StatusBadGateway, e.provider + " denied the request. Check the API key and model access."
	case e.status == http.StatusTooManyRequests:
		return http.StatusTooManyRequests, e.provider + " is rate-limiting requests or the API account is out of quota."
	case e.status == 529 || e.code == "overloaded_error":
		return http.StatusServiceUnavailable, e.provider + " is overloaded right now. Try again in a moment."
	default:
		return http.StatusBadGateway, "The agent could not complete this turn. Check the server logs or try again."
	}
}

// ProviderInfo describes a model provider for setup.
type ProviderInfo struct {
	Name, Label, KeyEnv, DefaultModel string
}

// Providers lists the model providers agent.provider accepts, by name.
func Providers() []ProviderInfo {
	list := make([]ProviderInfo, 0, len(providers))
	for name, p := range providers {
		list = append(list, ProviderInfo{Name: name, Label: p.label, KeyEnv: p.keyEnv, DefaultModel: p.defaultModel})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}
