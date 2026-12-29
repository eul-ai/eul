package terminal

import (
	"fmt"
	"strings"
	"time"

	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/terminal/text"
)

const maxJobRows = 6

func renderJobs(jobs []background.JobStatus, height int) []styledLine {
	hidden := 0
	if len(jobs) > height {
		hidden = len(jobs) - height + 1
		jobs = jobs[:height-1]
	}

	now := time.Now()
	lines := make([]styledLine, 0, height)
	for _, job := range jobs {
		lines = append(lines, renderJob(job, now))
	}
	if hidden > 0 {
		lines = append(lines, styledLine{text: fmt.Sprintf("... (%d more)", hidden), style: lineStyle{foreground: currentTheme.muted}, padding: 1})
	}
	return lines
}

func renderJob(job background.JobStatus, now time.Time) styledLine {
	details := make([]string, 0, 4)
	if job.Details != "" {
		details = append(details, job.Details)
	}
	details = append(details, jobElapsed(job.Started, now))
	switch {
	case job.Usage.InputTokens > 0 || job.Usage.OutputTokens > 0:
		details = append(details, formatTokens(job.Usage.InputTokens)+" input", formatTokens(job.Usage.OutputTokens)+" output")
	case job.Usage.TotalTokens > 0:
		details = append(details, formatTokens(job.Usage.TotalTokens)+" processed")
	}

	spans := []text.Span{
		{Text: job.ID, Style: text.Style{Bold: true}},
		{Text: "  "},
		{Text: string(job.State), Style: text.Style{Foreground: jobStateForeground(job.State)}},
		{Text: " (" + strings.Join(details, ", ") + ")"},
	}
	if job.Description != "" {
		spans = append(spans, text.Span{Text: " — " + job.Description})
	}
	return styledLine{spans: spans, style: lineStyle{foreground: currentTheme.muted}, padding: 1}
}

func jobStateForeground(state background.State) text.Foreground {
	if state == background.StateCanceling {
		return text.ForegroundWarning
	}
	return text.ForegroundWorking
}

func jobElapsed(started, now time.Time) string {
	return max(0, now.Sub(started)).Truncate(time.Second).String()
}
