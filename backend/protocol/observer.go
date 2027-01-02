package protocol

import "github.com/eul-ai/eul/agent"

// Observer passes on streamed output to the callbacks that are set.
type Observer struct {
	sinks agent.StreamObserver
}

func NewObserver(sinks agent.StreamObserver) Observer {
	return Observer{sinks: sinks}
}

func (observer Observer) Text(text string) {
	if text != "" && observer.sinks.Text != nil {
		observer.sinks.Text(text)
	}
}

func (observer Observer) Reasoning(text string) {
	if text != "" && observer.sinks.Reasoning != nil {
		observer.sinks.Reasoning(text)
	}
}

func (observer Observer) ToolCall(id, name, arguments string) {
	if observer.sinks.ToolCall != nil {
		observer.sinks.ToolCall(agent.ToolCallSnapshot{ID: id, Name: name, RawArguments: arguments})
	}
}

func (observer Observer) HostedTool(snapshot agent.HostedToolSnapshot) {
	if snapshot.ID != "" && observer.sinks.HostedTool != nil {
		observer.sinks.HostedTool(snapshot)
	}
}
