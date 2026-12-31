package tool

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/subagent"
)

func TestSubagentLaunchUsesPerTaskPolicyDefaultsAndValidation(t *testing.T) {
	requests := make(chan subagent.Task, 2)
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	run := func(_ context.Context, task subagent.Task, _ func(agent.Usage)) (string, error) {
		requests <- task
		return "", nil
	}
	launch := NewLaunchSubagents(manager, run, []agent.ThinkingLevel{agent.ThinkingLow, agent.ThinkingMedium}, agent.NewSettings(agent.ThinkingHigh, false))

	result, err := launch.Execute(context.Background(), testRun(`{"tasks":[{"description":"default","prompt":"default"},{"description":"custom","prompt":"custom","thinking_level":"low"}]}`))
	if err != nil || result.IsError {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}
	for range 2 {
		task := <-requests
		if task.Prompt == "default" && task.ThinkingLevel != agent.ThinkingMedium {
			t.Fatalf("default task = %+v", task)
		}
		if task.Prompt == "custom" && task.ThinkingLevel != agent.ThinkingLow {
			t.Fatalf("custom task = %+v", task)
		}
	}

	for _, arguments := range []string{
		`{"tasks":[]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect"},{"description":"blank prompt","prompt":" "}]}`,
		`{"tasks":[{"description":" ","prompt":"blank description"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect","thinking_level":"max"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect","thinking_level":"invalid"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect"}],"thinking_level":"medium"}`,
	} {
		result, err := launch.Execute(context.Background(), testRun(arguments))
		if err != nil || !result.IsError {
			t.Fatalf("arguments = %s, result = %+v, error = %v", arguments, result, err)
		}
	}
	if checkpoint := manager.Checkpoint(); checkpoint.NextID != 2 {
		t.Fatalf("rejected launches started jobs: %+v", checkpoint)
	}
}

func TestSubagentLaunchPresentationWaitsForTasks(t *testing.T) {
	launch := NewLaunchSubagents(nil, nil, nil, nil)
	if got := launch.Presentation(`{"tasks":[{"description":"a"`); !got.Equal(agent.ToolPresentation{}) {
		t.Fatalf("presentation without tasks = %+v", got)
	}
	if got := launch.Presentation(`{"tasks":[{"description":"a"}]}`); got.Arguments == "" {
		t.Fatal("presentation leaves out the tasks")
	}
}

func TestSubagentLaunchSchemaPlacesPolicyOnTasks(t *testing.T) {
	schema := decodeSchema(t, NewLaunchSubagents(nil, nil, []agent.ThinkingLevel{agent.ThinkingLow, agent.ThinkingMedium}, nil).Definition().Parameters)
	if !slices.Equal(schema.Required, []string{"tasks"}) || schema.Properties["tasks"].Items == nil {
		t.Fatalf("launch schema = %+v", schema)
	}

	task := schema.Properties["tasks"].Items
	if !slices.Equal(task.Required, []string{"description", "prompt", "thinking_level"}) {
		t.Fatalf("task schema = %+v", task)
	}
	if !reflect.DeepEqual(task.Properties["thinking_level"].Type, []any{"string", "null"}) {
		t.Fatalf("thinking level schema = %+v", task.Properties["thinking_level"])
	}
}

func TestSubagentLaunchSchemaListsSupportedThinkingLevels(t *testing.T) {
	definition := NewLaunchSubagents(nil, nil, []agent.ThinkingLevel{agent.ThinkingLow, agent.ThinkingHigh}, nil).Definition()
	description := decodeSchema(t, definition.Parameters).Properties["tasks"].Items.Properties["thinking_level"].Description
	for level, want := range map[agent.ThinkingLevel]bool{agent.ThinkingLow: true, agent.ThinkingHigh: true, agent.ThinkingMinimal: false} {
		if strings.Contains(description, string(level)) != want {
			t.Fatalf("thinking level description = %q, want %q listed = %t", description, level, want)
		}
	}
}
