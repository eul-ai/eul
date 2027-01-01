package codex

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
)

func TestOpenChecksAuthenticationAndLoadsModels(t *testing.T) {
	httpClient := handlerClient(serveModels)
	if _, err := open(context.Background(), t.TempDir(), httpClient); !errors.Is(err, backend.ErrLoginRequired) {
		t.Fatalf("open() without credentials error = %v, want ErrLoginRequired", err)
	}

	home := t.TempDir()
	writeCredential(t, filepath.Join(home, "auth.json"), "access")
	opened, err := open(context.Background(), home, httpClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := opened.Provider.(provider); !ok {
		t.Fatalf("provider = %T", opened.Provider)
	}
	if _, err := opened.Model("gpt-6-astra"); err != nil {
		t.Fatal(err)
	}
}

func TestReviewerIsUsableButNotListed(t *testing.T) {
	home := t.TempDir()
	writeCredential(t, filepath.Join(home, "auth.json"), "access")
	opened, err := open(context.Background(), home, handlerClient(serveModels))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Model(opened.ReviewerModel); opened.ReviewerModel == "" || err == nil {
		t.Fatalf("reviewer = %q, listed = %t", opened.ReviewerModel, err == nil)
	}
	request := agent.Request{Model: opened.ReviewerModel, ThinkingLevel: agent.ThinkingLow}
	if _, err := opened.Provider.(provider).codec.Options(request); err != nil {
		t.Fatal(err)
	}
}

func TestOpenReportsUnavailableModels(t *testing.T) {
	home := t.TempDir()
	writeCredential(t, filepath.Join(home, "auth.json"), "access")
	_, err := open(context.Background(), home, handlerClient(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	if err == nil || errors.Is(err, backend.ErrLoginRequired) {
		t.Fatalf("open() error = %v", err)
	}
}
