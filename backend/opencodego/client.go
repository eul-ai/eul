package opencodego

import (
	"context"
	"fmt"
	"net/http"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/protocol"
)

type provider struct {
	models  map[string]modelInfo
	clients map[wireProtocol]*protocol.Client
}

func newProvider(apiKey, baseURL string, httpClient *http.Client, models map[string]modelInfo) *provider {
	return &provider{models: models, clients: newProtocolClients(apiKey, baseURL, httpClient, models)}
}

func (provider *provider) client(model string) (*protocol.Client, error) {
	info, ok := provider.models[model]
	if !ok {
		return nil, fmt.Errorf("opencode go: model %q is not supported", model)
	}
	return provider.clients[info.protocol], nil
}

func (provider *provider) Generate(ctx context.Context, request agent.Request, observer agent.StreamObserver) (agent.Response, error) {
	client, err := provider.client(request.Model)
	if err != nil {
		return agent.Response{}, err
	}
	return client.Generate(ctx, request, observer)
}

func (provider *provider) Compact(ctx context.Context, request agent.Request) (agent.CompactResponse, error) {
	client, err := provider.client(request.Model)
	if err != nil {
		return agent.CompactResponse{}, err
	}
	return client.Compact(ctx, request)
}
