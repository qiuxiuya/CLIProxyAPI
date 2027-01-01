package management

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/balance"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

// balanceReader is the process-wide cache for custom provider balance reads so
// the sidebar can poll cheaply between configuration edits.
var balanceReader = balance.NewReader()

// providerBalanceRequest selects the balance of one configured provider.
type providerBalanceRequest struct {
	Name string `json:"name"`
}

// balanceRequests builds the balance requests from the current config. Every
// enabled OpenAI-compatible provider with an API key contributes one request;
// a provider with explicit balance settings also contributes one even without
// keys (for relays that identify the account by a token).
func (h *Handler) balanceRequests(cfg *config.Config) []balance.Request {
	if cfg == nil {
		return nil
	}
	out := make([]balance.Request, 0, len(cfg.OpenAICompatibility))
	for i := range cfg.OpenAICompatibility {
		compat := cfg.OpenAICompatibility[i]
		if compat.Disabled {
			continue
		}
		key := ""
		if len(compat.APIKeyEntries) > 0 {
			key = strings.TrimSpace(compat.APIKeyEntries[0].APIKey)
		}
		if key == "" && compat.BalanceURL == "" && compat.BalanceToken == "" {
			continue
		}
		out = append(out, balance.Request{
			Name:          compat.Name,
			BaseURL:       compat.BaseURL,
			Key:           key,
			Headers:       compat.Headers,
			BalanceURL:    compat.BalanceURL,
			BalancePath:   compat.BalancePath,
			BalanceMethod: compat.BalanceMethod,
			BalanceToken:  compat.BalanceToken,
		})
	}
	return out
}

// GetProviderBalances returns the cached balance snapshot for all configured
// custom providers. ?refresh=true forces a reread.
func (h *Handler) GetProviderBalances(c *gin.Context) {
	cfg := h.configSnapshot()
	requests := h.balanceRequests(cfg)
	force := strings.EqualFold(strings.TrimSpace(c.Query("refresh")), "true")
	snapshot := balanceReader.Snapshot(c.Request.Context(), requests, force)
	c.JSON(http.StatusOK, gin.H{
		"providers":  snapshot.Providers,
		"updated_at": snapshot.UpdatedAt,
	})
}

// FetchProviderBalance reads one custom provider's balance and returns it
// immediately, without touching the cache. The provider is selected by ?name=
// or JSON body {"name": "..."}; an absent name falls back to ?index=.
func (h *Handler) FetchProviderBalance(c *gin.Context) {
	cfg := h.configSnapshot()
	if cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config unavailable"})
		return
	}
	name := strings.TrimSpace(c.Query("name"))
	if name == "" {
		var body providerBalanceRequest
		if errBind := c.ShouldBindJSON(&body); errBind == nil {
			name = strings.TrimSpace(body.Name)
		}
	}
	index := -1
	if rawIndex := strings.TrimSpace(c.Query("index")); rawIndex != "" {
		var parsed int
		if _, errScan := fmt.Sscanf(rawIndex, "%d", &parsed); errScan == nil {
			index = parsed
		}
	}
	compat := findOpenAICompat(cfg, name, index)
	if compat == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "provider not found"})
		return
	}
	key := ""
	if len(compat.APIKeyEntries) > 0 {
		key = strings.TrimSpace(compat.APIKeyEntries[0].APIKey)
	}
	req := balance.Request{
		Name:          compat.Name,
		BaseURL:       compat.BaseURL,
		Key:           key,
		Headers:       compat.Headers,
		BalanceURL:    compat.BalanceURL,
		BalancePath:   compat.BalancePath,
		BalanceMethod: compat.BalanceMethod,
		BalanceToken:  compat.BalanceToken,
	}
	result := balance.Get(c.Request.Context(), req, "")
	// Invalidate the cache so a subsequent snapshot picks up the fresh read.
	balanceReader.Invalidate()
	c.JSON(http.StatusOK, result)
}

func findOpenAICompat(cfg *config.Config, name string, index int) *config.OpenAICompatibility {
	if cfg == nil {
		return nil
	}
	if index >= 0 && index < len(cfg.OpenAICompatibility) {
		return &cfg.OpenAICompatibility[index]
	}
	if name == "" {
		return nil
	}
	for i := range cfg.OpenAICompatibility {
		if strings.EqualFold(strings.TrimSpace(cfg.OpenAICompatibility[i].Name), name) {
			return &cfg.OpenAICompatibility[i]
		}
	}
	return nil
}

// invalidateProviderBalanceCache clears the provider balance cache so the next
// GET reads fresh values. Called after a custom provider is added or edited.
func invalidateProviderBalanceCache() {
	balanceReader.Invalidate()
}
