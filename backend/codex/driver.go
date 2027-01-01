package codex

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/codex/oauth"
)

const ID = "openai-codex"

func New() backend.Backend {
	return backend.Backend{
		ID:   ID,
		Name: "OpenAI Codex",
		Open: func(ctx context.Context, home, _ string) (*backend.Runtime, error) {
			return open(ctx, home, nil)
		},
		Auth: func(home string) backend.Authenticator { return newManager(home) },
	}
}

func newManager(home string) *oauth.Manager {
	return oauth.NewManager(filepath.Join(home, "auth.json"))
}

func open(ctx context.Context, home string, httpClient *http.Client) (*backend.Runtime, error) {
	manager := newManager(home)
	credential, err := manager.Resolve(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", backend.ErrLoginRequired, err)
	}
	models, err := loadModels(ctx, credential, httpClient)
	if err != nil {
		return nil, err
	}

	usable := maps.Clone(models)
	usable[reviewerModel] = backend.ModelMetadata{ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingLow: "low"}}
	return &backend.Runtime{
		Provider: newProvider(manager, httpClient, usable),
		Usage: func(ctx context.Context) (backend.AccountUsage, error) {
			return loadUsage(ctx, manager, httpClient)
		},
		Catalog:       models,
		ReviewerModel: reviewerModel,
	}, nil
}
