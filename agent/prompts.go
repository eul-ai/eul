package agent

// PromptQueue holds the prompts the user sends while a turn runs. The engine
// takes them after a round of tool calls and before a turn would end.
type PromptQueue interface {
	// NextPrompt removes and returns the first prompt.
	NextPrompt() (Content, bool)
	// PromptQueued returns a channel that is closed once a prompt is waiting.
	PromptQueued() <-chan struct{}
}
