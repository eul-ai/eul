package agent

const (
	compactionThresholdPercent = 90
	maxStateBytes              = 16 * 1024 * 1024
	estimatedImageTokens       = 1_024
	estimatedBytesPerToken     = 4
)

func shouldCompact(request Request, usage Usage, contextWindow int64) bool {
	switch {
	case len(request.State) == 0:
		return false
	case len(request.State) > maxStateBytes:
		return true
	case usage.TotalTokens <= 0 || contextWindow <= 0:
		return false
	}

	limit := contextWindow * compactionThresholdPercent / 100
	return usage.TotalTokens >= limit || estimateInputTokens(request.Inputs) >= limit-usage.TotalTokens
}

func estimateInputTokens(inputs []Input) int64 {
	var total int64
	for _, input := range inputs {
		for _, part := range input.Content {
			if part.Kind == ContentPartImage {
				total += estimatedImageTokens
			}
		}
		total += int64(len(input.PlainText())+estimatedBytesPerToken-1) / estimatedBytesPerToken
	}
	return total
}
