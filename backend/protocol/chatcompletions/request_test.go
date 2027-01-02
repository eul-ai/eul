package chatcompletions

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
)

func TestBuildRequestEncodesInputsToolsAndState(t *testing.T) {
	stateMessage := json.RawMessage(`{"role":"assistant","content":"earlier"}`)
	codec := Codec{Options: func(agent.Request) (RequestOptions, error) { return RequestOptions{}, nil }}
	wire, newMessages, err := codec.Build(agent.Request{
		Model:        "model",
		Instructions: "instructions",
		Inputs: []agent.Input{
			agent.NewUserInput(
				agent.ContentPart{Kind: agent.ContentPartText, Text: "look "},
				agent.ContentPart{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("png")}},
				agent.ContentPart{Kind: agent.ContentPartText, Text: "here"},
			),
			agent.NewToolResultInput(agent.ToolResult{CallID: "call_1", Tool: "read", Output: "failed", IsError: true}),
		},
		Tools: []agent.ToolDefinition{{
			Name:        "read",
			Description: "Read a file",
			Parameters:  json.RawMessage(`{"type":"object"}`),
		}},
	}, []json.RawMessage{stateMessage})
	if err != nil {
		t.Fatal(err)
	}
	request := wire.(createRequest)
	if request.Model != "model" || len(request.Messages) != 4 || len(newMessages) != 2 || len(request.Tools) != 1 || !request.Tools[0].Function.Strict {
		t.Fatalf("request = %+v, new=%d", request, len(newMessages))
	}

	var system message
	if err := json.Unmarshal(request.Messages[0], &system); err != nil || system.Role != "system" || system.Content != "instructions" {
		t.Fatalf("system message = %s, error = %v", request.Messages[0], err)
	}
	if string(request.Messages[1]) != string(stateMessage) {
		t.Fatalf("state message = %s", request.Messages[1])
	}
	var user struct {
		Role    string        `json:"role"`
		Content []contentPart `json:"content"`
	}
	if err := json.Unmarshal(request.Messages[2], &user); err != nil {
		t.Fatal(err)
	}
	if user.Role != "user" || len(user.Content) != 3 || user.Content[0].Text != "look " || user.Content[2].Text != "here" || !strings.HasPrefix(user.Content[1].ImageURL.URL, "data:image/png;base64,") {
		t.Fatalf("user message = %+v", user)
	}
	var tool message
	if err := json.Unmarshal(request.Messages[3], &tool); err != nil || tool.Role != "tool" || tool.ToolCallID != "call_1" || tool.Content != "[tool error]\nfailed" {
		t.Fatalf("tool message = %s, error = %v", request.Messages[3], err)
	}
}

func TestEncodeUserContentConcatenatesTextOnlyParts(t *testing.T) {
	content, err := encodeUserContent(agent.Content{
		{Kind: agent.ContentPartText, Text: "one"},
		{Kind: agent.ContentPartText, Text: "two"},
	})
	if err != nil || content != "onetwo" {
		t.Fatalf("content = %#v", content)
	}
}

func TestNonStrictTools(t *testing.T) {
	codec := Codec{Options: func(agent.Request) (RequestOptions, error) { return RequestOptions{}, nil }}
	wire, _, err := codec.Build(agent.Request{Tools: []agent.ToolDefinition{{Name: "remote", NonStrict: true}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(wire.(createRequest).Tools)
	if err != nil || !strings.Contains(string(data), `"strict":false`) {
		t.Fatalf("tools = %s, error = %v", data, err)
	}
}
