package codex

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/codex/oauth"
	"github.com/eul-ai/eul/backend/protocol"
	"github.com/eul-ai/eul/backend/protocol/responses"
)

const (
	baseURL            = "https://chatgpt.com/backend-api"
	accountHTTPTimeout = 30 * time.Second
)

type provider struct {
	*protocol.Client
	codec responses.Codec
}

func newProvider(manager *oauth.Manager, httpClient *http.Client, models map[string]backend.ModelMetadata) provider {
	codec := responses.Codec{InboxAsAgentMessage: true, Options: func(request agent.Request) (responses.RequestOptions, error) {
		return requestOptions(models[request.Model], request)
	}}
	return provider{
		Client: protocol.New(protocol.Options{
			Codec:       codec,
			HTTPClient:  httpClient,
			Endpoint:    baseURL + "/codex/responses",
			ErrorPrefix: "openai",
			PrepareRequest: func(ctx context.Context, request *http.Request) error {
				return prepareRequest(ctx, manager, request)
			},
		}),
		codec: codec,
	}
}

func prepareRequest(ctx context.Context, manager *oauth.Manager, request *http.Request) error {
	credential, err := resolveCredential(ctx, manager)
	if err != nil {
		return err
	}
	setCredentialHeaders(request, credential)
	request.Header.Set("x-codex-beta-features", "remote_compaction_v2")
	request.Header.Set("OpenAI-Beta", "responses=experimental")
	return nil
}

func requestOptions(model backend.ModelMetadata, request agent.Request) (responses.RequestOptions, error) {
	reasoning, err := reasoningFor(model, request)
	if err != nil {
		return responses.RequestOptions{}, err
	}

	serviceTier := ""
	if request.FastMode {
		serviceTier = fastServiceTier
	}
	options := responses.RequestOptions{
		Reasoning:         reasoning,
		ServiceTier:       serviceTier,
		TextVerbosity:     "low",
		Include:           []string{"reasoning.encrypted_content"},
		ToolChoice:        "auto",
		ParallelToolCalls: true,
	}
	if model.WebSearch {
		options.HostedTools = []string{"web_search"}
	}
	return options, nil
}

func resolveCredential(ctx context.Context, manager *oauth.Manager) (oauth.AccessCredential, error) {
	credential, err := manager.Resolve(ctx)
	if err != nil {
		return oauth.AccessCredential{}, fmt.Errorf("openai: resolve authentication: %w", err)
	}
	return credential, nil
}

func setCredentialHeaders(request *http.Request, credential oauth.AccessCredential) {
	request.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	request.Header.Set("chatgpt-account-id", credential.AccountID)
	request.Header.Set("originator", "eul")
	request.Header.Set("User-Agent", "eul")
}
