package abliteration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/eul-ai/eul/backend"
	backendhttp "github.com/eul-ai/eul/backend/httpclient"
)

const (
	defaultBaseURL        = "https://api.abliteration.ai/v1"
	credentialHTTPTimeout = 30 * time.Second
)

type driver struct {
	baseURL    string
	httpClient *http.Client
}

func New() backend.Backend {
	return backend.Backend{
		ID:     "abliteration",
		Name:   "Abliteration",
		Models: backend.Models{Main: modelMain, Fast: modelFast},
		Open:   driver{baseURL: defaultBaseURL}.open,
	}
}

func (driver driver) open(ctx context.Context, _ string) (*backend.Runtime, error) {
	apiKey := strings.TrimSpace(os.Getenv("ABLITERATION_API_KEY"))
	if apiKey == "" {
		return nil, errors.New("abliteration: ABLITERATION_API_KEY is required")
	}

	generationClient := backendhttp.CloneNoRedirects(driver.httpClient, 0)
	account := account{
		apiKey:  apiKey,
		baseURL: driver.baseURL,
		client:  backendhttp.CloneNoRedirects(generationClient, credentialHTTPTimeout),
	}
	catalog, err := account.loadModelCatalog(ctx)
	if err != nil {
		return nil, fmt.Errorf("abliteration: load models: %w", err)
	}

	models := buildModels(catalog)
	metadata := make(map[string]backend.ModelMetadata, len(models))
	for id, model := range models {
		metadata[id] = model.backendMetadata()
	}
	return &backend.Runtime{
		Provider: newClient(apiKey, driver.baseURL+"/responses", generationClient, models),
		Usage:    account.usage,
		Catalog:  metadata,
	}, nil
}
