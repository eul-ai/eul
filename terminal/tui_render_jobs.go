package terminal

import (
	"fmt"
	"strings"
	"time"

	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/terminal/text"
)

const maxJobRows = 6

// renderJobs starts with a blank row, which is all that shows at height 1.
func renderJobs(jobs []background.JobStatus, width, height int) []styledLine {
	lines := make([]styledLine, 1, height)
	rows := height - 1
	if rows == 0 {
		return lines
	}
	hidden := 0
	if len(jobs) > rows {
		hidden = len(jobs) - rows + 1
		jobs = jobs[:rows-1]
	}

	now := time.Now()
	for _, job := range jobs {
		lines = append(lines, renderJob(job, width, now))
	}
	if hidden > 0 {
		lines = append(lines, styledLine{
			column: contentColumn(width, ""),
			text:   fmt.Sprintf("%d more", hidden),
			style:  lineStyle{foreground: currentTheme.muted},
		})
	}
	return lines
}

func renderJob(job background.JobStatus, width int, now time.Time) styledLine {
	label := text.Span{Text: job.ID, Style: text.Style{Foreground: text.ForegroundWorking}}
	elapsed := max(0, now.Sub(job.Started)).Truncate(time.Second).String()
	if job.State == background.StateCanceling {
		label.Style.Foreground = text.ForegroundWarning
		elapsed = string(job.State) + detailSeparator + elapsed
	}

	details := make([]string, 0, 3)
	if job.Details != "" {
		details = append(details, job.Details)
	}
	switch {
	case job.Usage.InputTokens > 0 || job.Usage.OutputTokens > 0:
		details = append(details, formatTokens(job.Usage.InputTokens)+" in, "+formatTokens(job.Usage.OutputTokens)+" out")
	case job.Usage.TotalTokens > 0:
		details = append(details, formatTokens(job.Usage.TotalTokens)+" processed")
	}
	details = append(details, elapsed)

	column := contentColumn(width, label.Text)
	right, _ := reserveDetails([]text.Span{{Text: strings.Join(details, detailSeparator)}}, contentWidth(width, column))
	if right == nil {
		right = []text.Span{{Text: elapsed}}
	}
	return styledLine{
		label:   label,
		column:  column,
		text:    job.Description,
		details: right,
		style:   lineStyle{foreground: currentTheme.muted},
	}
}
