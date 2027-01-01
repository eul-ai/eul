package terminal

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/terminal/text"
)

// renderStatus drops the model before the usage when they do not both fit.
func renderStatus(model *tuiModel) styledLine {
	settings := model.session.Settings()
	name := model.model + detailSeparator + clip.SingleLine(string(settings.ThinkingLevel), 40)
	if settings.FastMode {
		name += detailSeparator + "fast"
	}
	if model.session.AutoMode() {
		name += detailSeparator + "auto"
	}
	context := "context " + contextText(model.contextTokens, model.contextWindow)
	usageLong, usageShort := providerUsageText(model.providerUsage, time.Now())

	line := styledLine{column: contentColumn(model.width, ""), style: lineStyle{foreground: currentTheme.muted}}
	available := contentWidth(model.width, line.column)
	for _, left := range []string{name, ""} {
		for _, usage := range []string{usageLong, usageShort} {
			right := context
			if usage != "" {
				right += " · " + usage
			}
			if text.Width(left)+len(detailSeparator)+text.Width(right) <= available {
				line.text, line.details = left, []text.Span{{Text: right}}
				return line
			}
		}
	}
	line.details = []text.Span{{Text: context}}
	return line
}

// renderMessage shows what eul is doing and what needs attention above the input.
func renderMessage(model *tuiModel) styledLine {
	line := styledLine{column: contentColumn(model.width, ""), spans: activitySpans(model)}
	var message text.Span
	switch {
	case model.activity.kind == activityError:
		message = text.Span{Text: model.activity.detail, Style: text.Style{Foreground: text.ForegroundFailure}}
	case model.conversation.top < model.conversation.bottom():
		message = mutedSpan("↓ more (alt+↓)")
	default:
		return line
	}

	if len(line.spans) > 0 {
		line.spans = append(line.spans, text.Span{Text: " ── ", Style: text.Style{Foreground: text.ForegroundYou}})
	}
	message.Text = text.Truncate(message.Text, contentWidth(model.width, line.column)-spansWidth(line.spans), true)
	line.spans = append(line.spans, message)
	return line
}

// activitySpans is empty when it is the user's turn.
func activitySpans(model *tuiModel) []text.Span {
	current := model.activity
	if current.kind == activityError && model.running {
		current = model.pendingToolActivity()
	}
	if !current.animated() || model.permission.active() {
		return nil
	}

	return []text.Span{{
		Text:  spinnerFrame(model.spinner) + " " + activityName(current),
		Style: text.Style{Foreground: text.ForegroundWorking},
	}}
}

func spinnerFrame(step int) string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[step%len(frames)]
}

func providerUsageText(usage backend.AccountUsage, now time.Time) (string, string) {
	windows := append([]backend.UsageWindow(nil), usage.Windows...)
	sort.SliceStable(windows, func(left, right int) bool {
		return windows[left].Duration < windows[right].Duration
	})

	validWindows := 0
	for _, window := range windows {
		if window.Duration > 0 {
			validWindows++
		}
	}

	long := make([]string, 0, validWindows)
	short := make([]string, 0, validWindows)
	for _, window := range windows {
		if window.Duration <= 0 {
			continue
		}
		used := min(100, max(0, window.UsedPercent))
		longText := fmt.Sprintf("usage %d%%", used)
		shortText := longText
		if validWindows > 1 {
			label := usageWindowLabel(window.Duration)
			longText = fmt.Sprintf("%s usage %d%%", label, used)
			shortText = fmt.Sprintf("%s %d%%", label, used)
		}
		if !window.ResetsAt.IsZero() {
			reset := resetCountdown(window.ResetsAt, now)
			if reset == "now" {
				longText += " (resets now)"
				shortText += " (resets now)"
			} else {
				longText += " (resets in " + reset + ")"
				shortText += " (resets in " + reset + ")"
			}
		}
		long = append(long, longText)
		short = append(short, shortText)
	}
	if usage.SessionUsageUSD != nil {
		amount := formatUSD(*usage.SessionUsageUSD) + " session"
		long = append(long, amount)
		short = append(short, amount)
	}
	if usage.LimitRemainingUSD != nil {
		amount := formatUSD(*usage.LimitRemainingUSD) + " left"
		long = append(long, amount)
		short = append(short, amount)
	}
	return strings.Join(long, " · "), strings.Join(short, " · ")
}

func formatUSD(amount float64) string {
	return fmt.Sprintf("$%.2f", amount)
}

func resetCountdown(reset, now time.Time) string {
	remaining := reset.Sub(now)
	if remaining <= 0 {
		return "now"
	}

	minutes := int64(remaining / time.Minute)
	if remaining%time.Minute != 0 {
		minutes++
	}
	days := minutes / (24 * 60)
	minutes -= days * 24 * 60
	hours := minutes / 60
	minutes -= hours * 60

	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dm", max(int64(1), minutes))
	}
}

func usageWindowLabel(duration time.Duration) string {
	switch {
	case duration%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(duration/(24*time.Hour)), 10) + "d"
	case duration%time.Hour == 0:
		return strconv.FormatInt(int64(duration/time.Hour), 10) + "h"
	case duration%time.Minute == 0:
		return strconv.FormatInt(int64(duration/time.Minute), 10) + "m"
	default:
		return duration.String()
	}
}

func activityName(activity activity) string {
	switch activity.kind {
	case activityThinking:
		return "thinking"
	case activityResponding:
		return "responding"
	case activityRetrying:
		return "retrying (" + activity.detail + ")"
	case activityCompacting:
		return "compacting"
	case activityCanceling:
		return "canceling"
	case activityTool:
		return toolLabel(activity.detail)
	default:
		return ""
	}
}

func contextText(tokens, window int64) string {
	if window <= 0 {
		return formatTokens(tokens)
	}
	return strconv.FormatInt(tokens*100/window, 10) + "%"
}

func formatTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000 && tokens%1_000_000 == 0:
		return strconv.FormatInt(tokens/1_000_000, 10) + "m"
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fm", float64(tokens)/1_000_000)
	case tokens >= 1_000 && tokens%1_000 == 0:
		return strconv.FormatInt(tokens/1_000, 10) + "k"
	case tokens >= 1_000:
		return fmt.Sprintf("%.1fk", float64(tokens)/1_000)
	default:
		return strconv.FormatInt(tokens, 10)
	}
}
