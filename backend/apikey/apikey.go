// Package apikey holds the backends that serve the Responses API to an API key
// from the environment.
package apikey

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/httpclient"
	"github.com/eul-ai/eul/backend/protocol"
	"github.com/eul-ai/eul/backend/protocol/responses"
)

const accountHTTPTimeout = 30 * time.Second

type config struct {
	id          string
	name        string
	keyVariable string
	baseURL     string
	models      backend.Models
	headers     map[string]string

	// checkKey loads the usage when the backend opens, for services that list
	// their models without a key.
	checkKey   bool
	loadModels func(context.Context, account) (map[string]backend.ModelMetadata, error)
	loadUsage  func(context.Context, account) (backend.AccountUsage, error)

	reportsCost        bool
	sendsSessionID     bool
	encryptedReasoning bool
}

type account struct {
	config config
	apiKey string
	client *http.Client
}

func (config config) backend() backend.Backend {
	return backend.Backend{
		ID:     config.id,
		Name:   config.name,
		Models: config.models,
		Open: func(ctx context.Context, _ string) (*backend.Runtime, error) {
			return config.open(ctx, nil)
		},
	}
}

func (config config) open(ctx context.Context, httpClient *http.Client) (*backend.Runtime, error) {
	apiKey := strings.TrimSpace(os.Getenv(config.keyVariable))
	if apiKey == "" {
		return nil, fmt.Errorf("%s: %s is required", config.id, config.keyVariable)
	}

	account := account{
		config: config,
		apiKey: apiKey,
		client: httpclient.CloneNoRedirects(httpClient, accountHTTPTimeout),
	}
	if config.checkKey {
		if _, err := config.loadUsage(ctx, account); err != nil {
			return nil, fmt.Errorf("%s: validate API key: %w", config.id, err)
		}
	}
	models, err := config.loadModels(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("%s: load models: %w", config.id, err)
	}

	return &backend.Runtime{
		Provider:    account.newProvider(httpClient, models),
		Usage:       account.usage,
		Catalog:     models,
		ReportsCost: config.reportsCost,
	}, nil
}

func (account account) usage(ctx context.Context) (backend.AccountUsage, error) {
	usage, err := account.config.loadUsage(ctx, account)
	if err != nil {
		return backend.AccountUsage{}, fmt.Errorf("%s: load usage: %w", account.config.id, err)
	}
	return usage, nil
}

func (account account) newProvider(httpClient *http.Client, models map[string]backend.ModelMetadata) agent.Provider {
	return protocol.New(protocol.Options{
		Codec: responses.Codec{Options: func(request agent.Request) (responses.RequestOptions, error) {
			return account.config.requestOptions(models[request.Model], request)
		}},
		HTTPClient:  httpClient,
		Endpoint:    account.config.baseURL + "/responses",
		ErrorPrefix: account.config.id,
		PrepareRequest: func(_ context.Context, request *http.Request) error {
			account.authorize(request)
			return nil
		},
	})
}

func (config config) requestOptions(model backend.ModelMetadata, request agent.Request) (responses.RequestOptions, error) {
	effort, err := model.Effort(request)
	if err != nil {
		return responses.RequestOptions{}, err
	}

	options := responses.RequestOptions{ToolChoice: "auto", ParallelToolCalls: true}
	if config.sendsSessionID {
		options.SessionID = request.SessionID
	}
	if effort == "" {
		return options, nil
	}

	options.Reasoning = &responses.Reasoning{Effort: effort}
	if config.encryptedReasoning {
		options.Include = []string{"reasoning.encrypted_content"}
	}
	return options, nil
}

func (account account) authorize(request *http.Request) {
	account.identify(request)
	request.Header.Set("Authorization", "Bearer "+account.apiKey)
}

func (account account) identify(request *http.Request) {
	request.Header.Set("User-Agent", "eul")
	for name, value := range account.config.headers {
		request.Header.Set(name, value)
	}
}

func thinkingLevels(efforts agent.ThinkingLevelMap) agent.ThinkingLevelMap {
	if len(efforts) == 0 {
		return agent.ThinkingLevelMap{agent.ThinkingOff: ""}
	}
	return efforts
}
