package terminal

import (
	"strings"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/terminal/text"
)

type jobRow struct {
	ID          string
	Description string
	Details     string
	State       background.State
	Started     time.Time
	Finished    time.Time
	Usage       agent.Usage
}

func jobRows(status background.Status) []jobRow {
	rows := make([]jobRow, 0, len(status.Active)+len(status.PendingCompletions))
	for _, job := range status.Active {
		rows = append(rows, jobRow{
			ID:          job.ID,
			Description: job.Description,
			Details:     job.Details,
			State:       job.State,
			Started:     job.Started,
			Usage:       job.Usage,
		})
	}
	for _, completion := range status.PendingCompletions {
		rows = append(rows, jobRow{
			ID:          completion.ID,
			Description: completion.Description,
			State:       completion.Status,
			Started:     completion.Started,
			Finished:    completion.Finished,
		})
	}
	return rows
}

func renderJobs(model *tuiModel, height int) []styledLine {
	now := time.Now()
	lines := make([]styledLine, 0, min(height, len(model.jobs.Active)+len(model.jobs.PendingCompletions)))
	rows := jobRows(model.jobs)
	lines = appendJobs(lines, "active", rows[:len(model.jobs.Active)], height, now)
	awaiting := rows[len(model.jobs.Active):]
	return appendJobs(lines, "awaiting delivery", awaiting, height, now)
}

func appendJobs(lines []styledLine, category string, jobs []jobRow, height int, now time.Time) []styledLine {
	for _, job := range jobs {
		if len(lines) >= height {
			break
		}
		state := string(job.State)
		details := make([]string, 0, 4)
		if job.Details != "" {
			details = append(details, job.Details)
		}
		details = append(details, jobElapsed(job.Started, job.Finished, now))
		switch {
		case job.Usage.InputTokens > 0 || job.Usage.OutputTokens > 0:
			details = append(details, formatTokens(job.Usage.InputTokens)+" input", formatTokens(job.Usage.OutputTokens)+" output")
		case job.Usage.TotalTokens > 0:
			details = append(details, formatTokens(job.Usage.TotalTokens)+" processed")
		}
		spans := []text.Span{
			{Text: category + " · ", Style: text.Style{Foreground: text.ForegroundDefault}},
			{Text: job.ID, Style: text.Style{Bold: true}},
			{Text: "  "},
			{Text: state, Style: text.Style{Foreground: jobStateForeground(job.State)}},
			{Text: " (" + strings.Join(details, ", ") + ")"},
		}
		if job.Description != "" {
			spans = append(spans, text.Span{Text: " — " + job.Description})
		}
		lines = append(lines, styledLine{
			spans:   spans,
			style:   lineStyle{foreground: currentTheme.muted},
			padding: 1,
		})
	}
	return lines
}

func jobStateForeground(state background.State) text.Foreground {
	switch state {
	case background.StateRunning:
		return text.ForegroundAccent
	case background.StateCanceling, background.StateCanceled:
		return text.ForegroundOrange
	case background.StateComplete:
		return text.ForegroundSuccess
	case background.StateFailed, background.StateInterrupted:
		return text.ForegroundError
	default:
		return text.ForegroundDefault
	}
}

func jobElapsed(started, finished, now time.Time) string {
	end := now
	if !finished.IsZero() {
		end = finished
	}
	elapsed := end.Sub(started)
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed.Truncate(time.Second).String()
}
