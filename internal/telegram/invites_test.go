package telegram

import (
	"net/url"
	"strings"
	"testing"
)

func TestInviteStatsAndCommandTextsExistInEveryLanguage(t *testing.T) {
	for name, texts := range map[string]map[string]map[string]string{"invites": inviteMessages, "stats": statsMessages, "commands": commandDescriptions} {
		for _, lang := range []string{"en", "ru"} {
			for key, ua := range texts["ua"] {
				text := texts[lang][key]
				if text == "" || strings.Count(text, "%d") != strings.Count(ua, "%d") || strings.Count(text, "%s") != strings.Count(ua, "%s") {
					t.Errorf("%s %s/%s = %q, ua = %q", name, lang, key, text, ua)
				}
			}
			if len(texts[lang]) != len(texts["ua"]) {
				t.Errorf("%s: %s has %d texts, ua has %d", name, lang, len(texts[lang]), len(texts["ua"]))
			}
		}
	}
	if InviteText("de", "title") != inviteMessages["ua"]["title"] || StatsText("de", "title") != statsMessages["ua"]["title"] ||
		CommandDescription("de", "help") != commandDescriptions["ua"]["help"] {
		t.Error("unknown language has no fallback")
	}
}

func TestInviteKeyboardSharesTheLink(t *testing.T) {
	const link = "https://t.me/btc_eth_usdt_bot?start=ref_abcdefghij"
	for _, lang := range []string{"ua", "en", "ru"} {
		button := InviteKeyboard(lang, link).InlineKeyboard[0][0]
		shared, err := url.Parse(*button.URL)
		if err != nil || shared.Host != "t.me" || shared.Path != "/share/url" || shared.Query().Get("url") != link || shared.Query().Get("text") != InviteText(lang, "share") {
			t.Errorf("%s share button: %s, %v", lang, *button.URL, err)
		}
		if strings.Contains(*button.URL, "+") {
			t.Errorf("%s: Telegram shows + instead of a space: %s", lang, *button.URL)
		}
	}
}

func TestAlertSwapCallbackRoundTrip(t *testing.T) {
	data := AlertSwapCallback(123456789, "BTC", 65388, 59160.5)
	if data != "alerts_swap_123456789_BTC_65388_59160.5" {
		t.Fatalf("data = %q", data)
	}
	if id, coin, target, pair, ok := ParseAlertSwap(data); !ok || id != 123456789 || coin != "BTC" || target != 65388 || pair != 59160.5 {
		t.Errorf("parsed %d %s %v %v %t", id, coin, target, pair, ok)
	}
	if _, _, _, pair, ok := ParseAlertSwap("alerts_swap_1_ETH_4000_0"); !ok || pair != 0 {
		t.Errorf("level without a pair: %v %t", pair, ok)
	}
	for _, raw := range []string{"alerts_swap_", "alerts_swap_0_BTC_1_2", "alerts_swap_x_BTC_1_2", "alerts_swap_1_BTC_0_2", "alerts_swap_1_BTC_2_2", "alerts_swap_1_BTC_1", "alerts_set_1_BTC_1_2"} {
		if _, _, _, _, ok := ParseAlertSwap(raw); ok {
			t.Errorf("%q is accepted", raw)
		}
	}
}
