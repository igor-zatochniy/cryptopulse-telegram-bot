package telegram

import "testing"

func TestPriceFormatting(t *testing.T) {
	for _, tc := range []struct {
		lang  string
		price float64
		usd   string
		uah   string
	}{
		{"ua", 62274.4, "$62\u00a0274", "62\u00a0274\u00a0₴"},
		{"ru", 2848413.2, "$2\u00a0848\u00a0413", "2\u00a0848\u00a0413\u00a0₴"},
		{"en", 2848413.2, "$2,848,413", "2,848,413\u00a0₴"},
		{"ua", 142.1, "$142.10", "142.10\u00a0₴"},
		{"ua", 999.996, "$1\u00a0000", "1\u00a0000\u00a0₴"},
		{"ua", 0.01234, "$0.0123", "0.0123\u00a0₴"},
	} {
		if got := FormatUSD(tc.lang, tc.price); got != tc.usd {
			t.Errorf("FormatUSD(%s, %v) = %q, want %q", tc.lang, tc.price, got, tc.usd)
		}
		if got := FormatUAH(tc.lang, tc.price); got != tc.uah {
			t.Errorf("FormatUAH(%s, %v) = %q, want %q", tc.lang, tc.price, got, tc.uah)
		}
	}
}

func TestPercentFormatting(t *testing.T) {
	for percent, want := range map[float64]string{1.844: "▲\u00a01.84%", -0.62: "▼\u00a00.62%", 0: "0.00%", -0.001: "0.00%"} {
		if got := FormatChange(percent); got != want {
			t.Errorf("FormatChange(%v) = %q, want %q", percent, got, want)
		}
	}
	for percent, want := range map[float64]string{5: "+5%", 4.98: "+5%", 5.03: "+5%", -7.5: "−7.5%", 0.05: "+0.05%", -99.99: "−99.99%", 1000: "+1000%"} {
		if got := FormatAlertPercent(percent); got != want {
			t.Errorf("FormatAlertPercent(%v) = %q, want %q", percent, got, want)
		}
	}
}
