package agent

import (
	"slices"
	"sync"
)

type toolEventTracker struct {
	mu            sync.Mutex
	tools         map[string]Tool
	sink          EventSink
	streamed      map[string]streamedTool
	order         []string
	observerEvent bool
}

type streamedTool struct {
	call         ToolCall
	presentation ToolPresentation
}

func newToolEventTracker(tools map[string]Tool, sink EventSink) *toolEventTracker {
	return &toolEventTracker{tools: tools, sink: sink, streamed: make(map[string]streamedTool)}
}

func (tracker *toolEventTracker) emitProvider(event Event) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	tracker.observerEvent = true
	tracker.sink(event)
}

func (tracker *toolEventTracker) sawObserverEvent() bool {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	return tracker.observerEvent
}

func (tracker *toolEventTracker) presentation(name, rawArguments string) ToolPresentation {
	tool, ok := tracker.tools[name]
	if !ok {
		return ToolPresentation{}
	}
	return tool.Presentation(rawArguments)
}

// observeSnapshot shows a call once it has a name, and again once its arguments
// describe it. The rest of the arguments only show when the call executes, because
// every snapshot has to be decoded from the start.
func (tracker *toolEventTracker) observeSnapshot(snapshot ToolCallSnapshot) {
	if snapshot.ID == "" || snapshot.Name == "" {
		return
	}

	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if !tracker.streamed[snapshot.ID].presentation.Equal(ToolPresentation{}) {
		return
	}
	call := ToolCall{ID: snapshot.ID, Name: snapshot.Name, Arguments: []byte(snapshot.RawArguments)}
	if tracker.showLocked(call) {
		tracker.observerEvent = true
	}
}

func (tracker *toolEventTracker) observeHostedTool(snapshot HostedToolSnapshot) {
	if !snapshot.Done {
		tracker.observeSnapshot(ToolCallSnapshot{ID: snapshot.ID, Name: snapshot.Name})
		return
	}

	call := ToolCall{ID: snapshot.ID, Name: snapshot.Name}
	tracker.end(call, ToolResult{
		CallID:       call.ID,
		Tool:         call.Name,
		IsError:      snapshot.Failed,
		Presentation: &ToolPresentation{Arguments: snapshot.Arguments},
	})
}

func (tracker *toolEventTracker) beginExecution(call ToolCall) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	tracker.showLocked(call)
	tracker.sink(Event{Kind: EventToolExecute, Call: call, Presentation: tracker.streamed[call.ID].presentation})
}

// showLocked reports whether the call had to be shown, because it is new or its
// arguments changed how it looks.
func (tracker *toolEventTracker) showLocked(call ToolCall) bool {
	presentation := tracker.presentation(call.Name, string(call.Arguments))
	current, exists := tracker.streamed[call.ID]
	tracker.streamed[call.ID] = streamedTool{call: call, presentation: presentation}

	switch {
	case !exists:
		tracker.order = append(tracker.order, call.ID)
		tracker.sink(Event{Kind: EventToolStart, Call: call, Presentation: presentation})
	case !current.presentation.Equal(presentation):
		tracker.sink(Event{Kind: EventToolUpdate, Call: call, Presentation: presentation})
	default:
		return false
	}
	return true
}

func (tracker *toolEventTracker) update(call ToolCall, next ToolPresentation) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	if tracker.streamed[call.ID].presentation.Equal(next) {
		return
	}
	tracker.streamed[call.ID] = streamedTool{call: call, presentation: next}
	tracker.sink(Event{Kind: EventToolUpdate, Call: call, Presentation: next})
}

func (tracker *toolEventTracker) end(call ToolCall, result ToolResult) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	presentation := tracker.streamed[call.ID].presentation
	if result.Presentation != nil {
		presentation = *result.Presentation
	}
	delete(tracker.streamed, call.ID)
	tracker.sink(Event{Kind: EventToolEnd, Call: call, Presentation: presentation, Result: result})
}

// failExcept ends the calls that were shown but are not among calls.
func (tracker *toolEventTracker) failExcept(calls []ToolCall, reason string) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	for _, id := range tracker.order {
		streamed, exists := tracker.streamed[id]
		if !exists || slices.ContainsFunc(calls, func(call ToolCall) bool { return call.ID == id }) {
			continue
		}
		delete(tracker.streamed, id)
		result := ToolResult{CallID: id, Tool: streamed.call.Name, Output: reason, IsError: true}
		tracker.sink(Event{Kind: EventToolEnd, Call: streamed.call, Presentation: streamed.presentation, Result: result})
	}
}
