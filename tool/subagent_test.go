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
	launch := NewLaunchSubagents(manager, run, uniformThinkingLevels(agent.ThinkingMedium), agent.NewSettings(agent.ThinkingHigh, false))

	result, err := launch.Execute(context.Background(), testRun(`{"tasks":[{"description":"default","prompt":"default"},{"description":"custom","prompt":"custom","model_profile":"fast","thinking_level":"medium"}]}`))
	if err != nil || result.IsError {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}
	for range 2 {
		task := <-requests
		if task.Prompt == "default" && (task.ModelProfile != subagent.ProfileMain || task.ThinkingLevel != agent.ThinkingMedium) {
			t.Fatalf("default task = %+v", task)
		}
		if task.Prompt == "custom" && (task.ModelProfile != subagent.ProfileFast || task.ThinkingLevel != agent.ThinkingMedium) {
			t.Fatalf("custom task = %+v", task)
		}
	}

	for _, arguments := range []string{
		`{"tasks":[]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect"},{"description":"blank prompt","prompt":" "}]}`,
		`{"tasks":[{"description":" ","prompt":"blank description"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect","model_profile":"unknown"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect","thinking_level":"max"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect","thinking_level":"invalid"}]}`,
		`{"tasks":[{"description":"inspect","prompt":"inspect"}],"model_profile":"fast"}`,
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

func TestSubagentLaunchSchemaPlacesPolicyOnTasks(t *testing.T) {
	schema := decodeSchema(t, NewLaunchSubagents(nil, nil, uniformThinkingLevels(agent.ThinkingMedium), nil).Definition().Parameters)
	if !slices.Equal(schema.Required, []string{"tasks"}) || schema.Properties["tasks"].Items == nil {
		t.Fatalf("launch schema = %+v", schema)
	}

	task := schema.Properties["tasks"].Items
	if !slices.Equal(task.Required, []string{"description", "prompt", "model_profile", "thinking_level"}) {
		t.Fatalf("task schema = %+v", task)
	}
	for _, name := range []string{"model_profile", "thinking_level"} {
		if !reflect.DeepEqual(task.Properties[name].Type, []any{"string", "null"}) {
			t.Fatalf("task %s schema = %+v", name, task.Properties[name])
		}
	}
}

func TestSubagentLaunchSchemaUsesProfileThinkingLevels(t *testing.T) {
	definition := NewLaunchSubagents(nil, nil, map[subagent.Profile][]agent.ThinkingLevel{
		subagent.ProfileFast:     {agent.ThinkingLow},
		subagent.ProfileBalanced: {agent.ThinkingMedium},
		subagent.ProfileMain:     {agent.ThinkingHigh},
	}, nil).Definition()
	description := decodeSchema(t, definition.Parameters).Properties["tasks"].Items.Properties["thinking_level"].Description
	for _, supported := range []string{"fast: low", "balanced: medium", "main: high"} {
		if !strings.Contains(description, supported) {
			t.Fatalf("thinking level description does not include %q: %q", supported, description)
		}
	}
	if strings.Contains(description, string(agent.ThinkingMinimal)) {
		t.Fatalf("thinking level description includes unsupported minimal level: %q", description)
	}
}

func TestSubagentLaunchFinalizesFailedPresentation(t *testing.T) {
	launch := NewLaunchSubagents(nil, nil, uniformThinkingLevels(agent.ThinkingMedium), nil)

	result, err := launch.Execute(context.Background(), testRun(`{"tasks":[{"description":"inspect","prompt":"inspect","thinking_level":"minimal"}]}`))
	if err != nil || !result.IsError || result.Presentation == nil {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}
	initial := launch.Presentation(`{"tasks":[{}]}`)
	if result.Presentation.Equal(initial) {
		t.Fatal("failed launch retained its pending presentation")
	}
}

func uniformThinkingLevels(levels ...agent.ThinkingLevel) map[subagent.Profile][]agent.ThinkingLevel {
	return map[subagent.Profile][]agent.ThinkingLevel{
		subagent.ProfileFast:     levels,
		subagent.ProfileBalanced: levels,
		subagent.ProfileMain:     levels,
	}
}
