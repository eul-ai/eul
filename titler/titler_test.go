package titler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
)

type testProvider func(agent.Request) (agent.Response, error)

func (provider testProvider) Generate(_ context.Context, request agent.Request, _ agent.StreamObserver) (agent.Response, error) {
	return provider(request)
}

func (testProvider) Compact(context.Context, agent.Request) (agent.CompactResponse, error) {
	return agent.CompactResponse{}, errors.New("compaction is unavailable")
}

func TestTitleIsSingleShortLine(t *testing.T) {
	arguments, err := json.Marshal(map[string]string{"title": "Fix\nthe login " + strings.Repeat("x", 2*maxTitleBytes)})
	if err != nil {
		t.Fatal(err)
	}
	titler := Titler{Model: "model", ThinkingLevel: agent.ThinkingLow, Provider: testProvider(func(request agent.Request) (agent.Response, error) {
		if request.Model != "model" || request.ThinkingLevel != agent.ThinkingLow || request.Inputs[0].PlainText() != "prompt" {
			t.Errorf("request = %+v", request)
		}
		return agent.Response{ToolCalls: []agent.ToolCall{{Name: titleTool.Name, Arguments: arguments}}}, nil
	})}
	title, err := titler.Title(context.Background(), "prompt")
	if err != nil || !strings.HasPrefix(title, "Fix the login x") || len(title) > maxTitleBytes {
		t.Fatalf("title = %q, error = %v", title, err)
	}
}

func TestTextAnswerIsNoTitle(t *testing.T) {
	titler := Titler{Provider: testProvider(func(agent.Request) (agent.Response, error) {
		return agent.Response{Text: "I fixed the login"}, nil
	})}
	if title, err := titler.Title(context.Background(), "prompt"); err == nil || title != "" {
		t.Fatalf("title = %q, error = %v", title, err)
	}
}

func TestLongPromptKeepsBothEnds(t *testing.T) {
	shortened := shorten("before " + strings.Repeat("─", maxPromptBytes) + " after")
	if !strings.HasPrefix(shortened, "before ") || !strings.HasSuffix(shortened, " after") || len(shortened) > maxPromptBytes+10 {
		t.Fatalf("prompt of %d bytes = %.20q", len(shortened), shortened)
	}
}
