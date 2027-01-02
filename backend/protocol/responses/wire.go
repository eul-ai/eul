package responses

import "encoding/json"

type createResponseRequest struct {
	SessionID         string            `json:"session_id,omitempty"`
	Model             string            `json:"model"`
	ServiceTier       string            `json:"service_tier,omitempty"`
	Instructions      string            `json:"instructions"`
	Input             []json.RawMessage `json:"input"`
	Tools             []responseTool    `json:"tools"`
	Store             bool              `json:"store"`
	Stream            bool              `json:"stream"`
	Include           []string          `json:"include,omitempty"`
	Text              *responseText     `json:"text,omitempty"`
	Reasoning         *Reasoning        `json:"reasoning,omitempty"`
	ToolChoice        string            `json:"tool_choice,omitempty"`
	ParallelToolCalls bool              `json:"parallel_tool_calls,omitempty"`
}

type responseText struct {
	Verbosity string `json:"verbosity"`
}

type Reasoning struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary,omitempty"`
}

type responseTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      bool            `json:"strict,omitempty"`
}

type inputMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type inputAgentMessage struct {
	Type      string                     `json:"type"`
	Author    string                     `json:"author"`
	Recipient string                     `json:"recipient"`
	Content   []agentMessageInputContent `json:"content"`
}

type agentMessageInputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type inputContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

type functionCallOutput struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}
