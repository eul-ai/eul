package codex

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
)

func TestOpenChecksAuthenticationAndLoadsModels(t *testing.T) {
	httpClient := handlerClient(serveModels)
	if _, err := open(context.Background(), t.TempDir(), httpClient); err == nil {
		t.Fatal("open() without credentials succeeded")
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

func TestOpenReportsUnavailableModels(t *testing.T) {
	home := t.TempDir()
	writeCredential(t, filepath.Join(home, "auth.json"), "access")
	if _, err := open(context.Background(), home, handlerClient(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	})); err == nil {
		t.Fatal("open() without models succeeded")
	}
}
