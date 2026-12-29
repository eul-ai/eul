package protocol

import "github.com/eul-ai/eul/agent"

// Observer passes on streamed output to the callbacks that are set.
type Observer struct {
	sinks agent.StreamObserver
}

func NewObserver(sinks agent.StreamObserver) Observer {
	return Observer{sinks: sinks}
}

func (observer Observer) Text(text string) error {
	if text == "" || observer.sinks.Text == nil {
		return nil
	}
	return observer.sinks.Text(text)
}

func (observer Observer) Reasoning(text string) error {
	if text == "" || observer.sinks.Reasoning == nil {
		return nil
	}
	return observer.sinks.Reasoning(text)
}

func (observer Observer) ToolCall(id, name, arguments string) error {
	if observer.sinks.ToolCall == nil {
		return nil
	}
	return observer.sinks.ToolCall(agent.ToolCallSnapshot{ID: id, Name: name, RawArguments: arguments})
}
