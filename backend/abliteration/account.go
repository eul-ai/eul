package abliteration

import (
	"context"
	"fmt"
	"net/http"

	"github.com/eul-ai/eul/backend"
	backendhttp "github.com/eul-ai/eul/backend/httpclient"
)

type account struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

type creditsResponse struct {
	Data credits `json:"data"`
}

type credits struct {
	TotalCredits float64 `json:"total_credits"`
	TotalUsage   float64 `json:"total_usage"`
}

func (account account) loadModelCatalog(ctx context.Context) (modelCatalog, error) {
	var result modelCatalog
	err := backendhttp.GetJSON(ctx, account.client, account.baseURL+"/models", account.authorize, &result)
	return result, err
}

func (account account) usage(ctx context.Context) (backend.AccountUsage, error) {
	var result creditsResponse
	if err := backendhttp.GetJSON(ctx, account.client, account.baseURL+"/credits", account.authorize, &result); err != nil {
		return backend.AccountUsage{}, fmt.Errorf("abliteration: load credits: %w", err)
	}

	remaining := result.Data.TotalCredits - result.Data.TotalUsage
	return backend.AccountUsage{LimitRemainingUSD: &remaining}, nil
}

func (account account) authorize(request *http.Request) {
	setHeaders(request, account.apiKey)
}
