package terminal

import (
	"fmt"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
)

const benchmarkResponse = "Response **%d** with `code` and enough text to exercise markdown wrapping across the conversation."

func newBenchmarkTerminal(b *testing.B, entries int) *testTerminal {
	b.Helper()
	terminal := newTestTerminal(b, 120, 40, nil)
	for index := range entries {
		terminal.session.Append(session.EntryAssistant, fmt.Sprintf(benchmarkResponse, index))
	}
	terminal.receive(session.Update{Kind: session.UpdateEvent})
	return terminal
}

func BenchmarkAppendStream(b *testing.B) {
	for _, chunks := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("chunks-%d", chunks), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				terminal := newTestTerminal(b, 120, 40, nil)
				for range chunks {
					terminal.deliver(terminal.session.event(agent.Event{Kind: agent.EventAssistantText, Text: "word "}))
				}
			}
		})
	}
}

func BenchmarkResizeConversation(b *testing.B) {
	for _, entries := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("entries-%d", entries), func(b *testing.B) {
			terminal := newBenchmarkTerminal(b, entries)
			width := 120
			b.ReportAllocs()
			for b.Loop() {
				width = 239 - width
				terminal.resize(width, 40)
				terminal.output.Reset()
			}
		})
	}
}

func BenchmarkRenderStreamingConversation(b *testing.B) {
	for _, entries := range []int{100, 1_000} {
		b.Run(fmt.Sprintf("entries-%d", entries), func(b *testing.B) {
			terminal := newBenchmarkTerminal(b, entries)
			terminal.startTurn()
			call := agent.ToolCall{ID: "call", Name: "bash"}
			terminal.events(agent.Event{Kind: agent.EventToolStart, Call: call})
			b.ReportAllocs()
			for index := 0; b.Loop(); index++ {
				terminal.events(agent.Event{Kind: agent.EventToolUpdate, Call: call, Presentation: agent.ToolPresentation{
					Lines: []string{fmt.Sprintf("output %d", index)},
				}})
				terminal.output.Reset()
			}
		})
	}
}
