package workers

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTruncateError(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		limit int
		want  string
	}{
		{name: "empty", limit: 5},
		{name: "short", text: "error", limit: 10, want: "error"},
		{name: "exact limit", text: "error", limit: 5, want: "error"},
		{name: "ASCII truncated", text: "error", limit: 3, want: "err"},
		{name: "whole multibyte rune", text: "\u0437\u0431\u0456\u0439", limit: 4, want: "\u0437\u0431"},
		{name: "split multibyte rune", text: "\u0437\u0431\u0456\u0439", limit: 3, want: "\u0437"},
		{name: "first rune exceeds limit", text: "\u0437", limit: 1},
		{name: "split four-byte rune", text: "a\U0001f680b", limit: 4, want: "a"},
		{name: "whole four-byte rune", text: "a\U0001f680b", limit: 5, want: "a\U0001f680"},
		{name: "unlimited", text: "\u0437\u0431\u0456\u0439", want: "\u0437\u0431\u0456\u0439"},
		{name: "negative limit", text: "error", limit: -1, want: "error"},
		{name: "invalid input", text: "a\xffb", limit: 3, want: "a?b"},
		{name: "invalid input unlimited", text: "a\xffb", want: "a?b"},
		{name: "database byte limit", text: strings.Repeat("a", 499) + "\u044f", limit: 500, want: strings.Repeat("a", 499)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TruncateError(tt.text, tt.limit)
			if got != tt.want {
				t.Fatalf("TruncateError(%q, %d) = %q, want %q", tt.text, tt.limit, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("TruncateError returned invalid UTF-8: %q", got)
			}
			if tt.limit > 0 && len(got) > tt.limit {
				t.Fatalf("TruncateError returned %d bytes, limit %d", len(got), tt.limit)
			}
		})
	}
}

func TestLockConnectionBudgetCoversEveryLongLivedHolder(t *testing.T) {
	requiredConnections := MaxTelegramUpdateWorkerCount +
		NotificationWorkerCount +
		TelegramReplyWorkerCount +
		CronLockConnectionReserve +
		LockPoolOperationalReserve
	if requiredConnections != DatabaseLockPoolMaxOpenConnections {
		t.Fatalf(
			"lock connection budget = %d, required = %d",
			DatabaseLockPoolMaxOpenConnections,
			requiredConnections,
		)
	}
}

func TestUncertainDeliveryRetryDelayGrowsAndBoundsDuplicates(t *testing.T) {
	for attempts, want := range map[int]time.Duration{
		0: time.Minute, 1: time.Minute, 2: 2 * time.Minute, 5: 16 * time.Minute,
		7: 64 * time.Minute, 8: 2 * time.Hour, 1000: 2 * time.Hour,
	} {
		if got := UncertainDeliveryRetryDelay(attempts); got != want {
			t.Errorf("UncertainDeliveryRetryDelay(%d) = %s, want %s", attempts, got, want)
		}
	}

	sends, elapsed := 1, time.Duration(0)
	for elapsed < PriceAlertDeliveryWindow {
		elapsed += UncertainDeliveryRetryDelay(sends)
		sends++
	}
	if sends > 20 {
		t.Fatalf("one alert can be sent %d times while Telegram responses are lost", sends)
	}
}
