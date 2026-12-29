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

func renderStatus(model *tuiModel, width int) (string, string, string) {
	spinner, activity := activityText(model)
	left := spinner + activity
	settings := model.session.Settings()
	modelText := model.model + " (" + clip.SingleLine(string(settings.ThinkingLevel), 40) + ")"
	if settings.FastMode {
		modelText += " fast"
	}
	if model.sessionID != "" {
		modelText += " · session " + text.Truncate(model.sessionID, 8, false)
	}
	contextLong, contextShort := contextText(model.contextTokens, model.contextWindow)
	usageLong, usageShort := providerUsageText(model.providerUsage, time.Now())

	candidates := []string{
		modelText + " · " + contextLong,
		modelText + " · " + contextShort,
		contextShort,
		"",
	}
	if usageLong != "" {
		candidates = []string{
			modelText + " · " + contextLong + " · " + usageLong,
			modelText + " · " + contextShort + " · " + usageShort,
			contextShort + " · " + usageShort,
			usageLong,
			usageShort,
			modelText + " · " + contextLong,
			contextShort,
			"",
		}
	}
	for _, right := range candidates {
		gap := 0
		if right != "" && left != "" {
			gap = 1
		}
		if text.Width(left)+gap+text.Width(right) <= width {
			return spinner, activity, right
		}
	}
	return spinner, text.Truncate(activity, width-text.Width(spinner), true), ""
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
	if usage.MonthlyUsageUSD != nil {
		amount := formatUSD(*usage.MonthlyUsageUSD) + "/mo"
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

func activityText(model *tuiModel) (string, string) {
	label := "ready"
	switch model.activity.kind {
	case activityThinking:
		label = "thinking"
	case activityResponding:
		label = "responding"
	case activityRetrying:
		label = "retrying"
		if model.activity.detail != "" {
			label += " (" + model.activity.detail + ")"
		}
	case activityCompacting:
		label = "compacting"
	case activityTool:
		label = model.activity.detail
	case activityCanceling:
		label = "canceling"
	case activityError:
		label = "error: " + model.activity.detail
	}
	if model.permission.active() {
		return "", "waiting for permission"
	}
	if !model.activity.animated() {
		return "", label
	}
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return frames[model.spinner%len(frames)], " " + label
}

func contextText(tokens, window int64) (string, string) {
	if window <= 0 {
		text := "context " + formatTokens(tokens)
		return text, text
	}

	text := fmt.Sprintf("context %d%%", tokens*100/window)
	return text, text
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
