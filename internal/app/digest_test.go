package app

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func firedAlert(symbol string, target float64, at time.Time) digestAlert {
	return digestAlert{symbol: symbol, percent: 5, target: target, firedAt: sql.NullTime{Time: at, Valid: true}}
}

func TestDigestHeadingTellsTheMainNews(t *testing.T) {
	morning := time.Date(2026, time.December, 26, 9, 0, 0, 0, time.UTC)
	night, day := morning.Add(-6*time.Hour), morning.Add(-20*time.Hour)
	active := digestAlert{symbol: "ETHUSDT", percent: 5, target: 1900}
	for _, tc := range []struct {
		name, lang, want string
		alerts           []digestAlert
		now              time.Time
		open             float64
	}{
		{"night", "ua", "Уночі BTC дійшов до твого рівня $65 388", []digestAlert{active, firedAlert("BTCUSDT", 65388, night)}, morning, 0},
		{"day", "ua", "За добу BTC дійшов до твого рівня $65 388", []digestAlert{firedAlert("BTCUSDT", 65388, day)}, morning, 0},
		{"evening digest", "en", "Over the past day BTC reached your level $65,388", []digestAlert{firedAlert("BTCUSDT", 65388, night)}, morning.Add(9 * time.Hour), 0},
		{"midnight digest", "ua", "За добу BTC дійшов до твого рівня $65 388", []digestAlert{firedAlert("BTCUSDT", 65388, morning.Add(14*time.Hour))}, morning.Add(15 * time.Hour), 0},
		{"several", "ru", "Ночью сработали алерты: BTC, SOL", []digestAlert{
			firedAlert("BTCUSDT", 65388, night), firedAlert("BTCUSDT", 68501, night), firedAlert("SOLUSDT", 150, night)}, morning, 0},
		{"rose", "ua", "BTC виріс на 5% за добу", []digestAlert{active}, morning, 100},
		{"fell", "en", "BTC is down 12.5% in 24 hours", nil, morning, 120},
		{"flat", "ru", "BTC за сутки почти не изменился", nil, morning, 105.05},
		{"unknown change", "ua", "Ціни на 09:00", nil, morning, 0},
	} {
		a := newScreenTestApp(tc.now)
		a.priceCache.StoreAt("BTCUSDT", 105, tc.now)
		a.priceCache.StoreDayOpen("BTCUSDT", 100, tc.now.Add(-time.Hour)) // Застаріла зміна не показується.
		if tc.open > 0 {
			a.priceCache.StoreDayOpen("BTCUSDT", tc.open, tc.now)
		}
		if got := plainSpaces(a.digestHeading(tc.lang, tc.alerts, tc.now)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDigestShowsPricesAndNearestLevel(t *testing.T) {
	now := time.Now().UTC()
	a := newCardTestApp(now)
	alerts := []digestAlert{
		{symbol: "BTCUSDT", percent: 10, target: 68501.8}, {symbol: "ETHUSDT", percent: -5, target: 1634.14},
		firedAlert("SOLUSDT", 142.2, now),
	}
	reply := a.digestScreen("ua", alerts, now)
	text, caption := plainSpaces(reply.text), plainSpaces(reply.card.Caption)
	for _, want := range []string{"Найближчий рівень: ETH ▼ $1 634, ще 5%.", "_Раз на день, без звуку_"} {
		if !strings.Contains(text, want) || !strings.Contains(caption, want) {
			t.Errorf("no %q in text:\n%s\ncaption:\n%s", want, text, caption)
		}
	}
	if !strings.Contains(text, "BTC *$62 274*") || strings.Contains(caption, "$62 274") {
		t.Errorf("prices belong to the text and the card:\n%s\n%s", text, caption)
	}
	card := reply.card.Card
	if len(card.Quotes) != len(trackedCoins)+1 || card.Quotes[0].Coin != "BTC" || !card.Quotes[4].InUAH || card.Date == "" {
		t.Errorf("card: %+v", card)
	}
	if got := keyboardData(reply.keyboard); got != "alerts_list alerts_home digest_menu digest_off" {
		t.Errorf("buttons: %s", got)
	}
	if empty := a.digestScreen("ua", alerts[2:], now); !strings.Contains(empty.text, "Активних алертів немає") {
		t.Errorf("no active alerts:\n%s", empty.text)
	}
	a.priceAlertsEnabled = false
	if off := a.digestScreen("ua", nil, now); strings.Contains(off.text, "алерт") || strings.Contains(keyboardData(off.keyboard), "alerts_") {
		t.Errorf("disabled alerts are offered:\n%s", off.text)
	}
}

func TestScheduleScreenTellsWhenTheNextDigestComes(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	a := newScreenTestApp(time.Now())
	a.kyivLoc = kyiv
	daily := subscription{subscribed: true, interval: digestIntervalMinutes, digestMinute: 540}
	// 06:59 UTC узимку — це 08:59 за Києвом, а влітку вже 09:59.
	for at, want := range map[time.Time]string{
		time.Date(2026, time.December, 26, 6, 59, 0, 0, time.UTC): "сьогодні", time.Date(2026, time.December, 26, 7, 0, 0, 0, time.UTC): "завтра",
		time.Date(2026, time.July, 26, 6, 59, 0, 0, time.UTC): "завтра",
	} {
		if got := a.scheduleScreen("ua", daily, at).text; !strings.HasPrefix(got, "*Зведення щодня о 09:00*") || !strings.HasSuffix(got, want+".") {
			t.Errorf("%s: %q, want %s", at, got, want)
		}
	}
	midnight := a.scheduleScreen("ua", subscription{subscribed: true, interval: digestIntervalMinutes}, time.Now())
	if !strings.HasPrefix(midnight.text, "*Зведення щодня о 00:00*") || !strings.HasSuffix(midnight.text, "Наступне прийде опівночі.") {
		t.Errorf("midnight: %q", midnight.text)
	}
	often := a.scheduleScreen("ua", subscription{subscribed: true, interval: 360, digestMinute: -1}, time.Now())
	if !strings.HasPrefix(often.text, "*Курс кожні 6 год*") || strings.Contains(often.keyboard.InlineKeyboard[0][2].Text, "•") {
		t.Errorf("interval: %+v", often)
	}
}

func TestDigestCallbacksFollowSubscriptionOrder(t *testing.T) {
	for data, want := range map[string]string{
		"digest_on": "subscription", "digest_off": "subscription", "digest_at_540": "interval",
		"digest_at_0": "interval", "digest_at_541": "interval",
		"settings_quiet_on": "quiet_nights", "settings_quiet_off": "quiet_nights", "settings_lang_en": "language", "settings_lang_de": "", "settings_menu": "",
		"digest_at_1440": "", "digest_at_x": "", "digest_menu": "", "digest_often": "", "digest_hours": "",
	} {
		if got := telegramMutationSetting(tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{
			Data: data, Message: &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 1}},
		}}); got != want {
			t.Errorf("%s = %q, want %q", data, got, want)
		}
	}
	for text, want := range map[string]string{"/time 07:30": "interval", "/interval 7": "interval", "/time": "", "/time soon": ""} {
		command, _, _ := strings.Cut(text, " ")
		if got := telegramMutationSetting(tgbotapi.Update{Message: &tgbotapi.Message{
			Text: text, Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(command)}},
		}}); got != want {
			t.Errorf("%s = %q, want %q", text, got, want)
		}
	}
}

func TestKyivClockChange(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{kyivLoc: kyiv}
	autumn, spring := time.Date(2026, time.October, 25, 1, 0, 0, 0, time.UTC), time.Date(2027, time.March, 28, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at, changed time.Time
		shift       int
	}{{autumn, autumn, 3600}, {spring.Add(-time.Second), autumn, 3600}, {spring, spring, -3600}} {
		if changed, shift := a.kyivClockChange(tc.at); !changed.Equal(tc.changed) || shift != tc.shift {
			t.Errorf("%s: %s %d, want %s %d", tc.at, changed, shift, tc.changed, tc.shift)
		}
	}
	a.kyivLoc = time.UTC
	if changed, shift := a.kyivClockChange(autumn); changed.Unix() != 0 || shift != 0 {
		t.Errorf("zone without changes: %s %d", changed, shift)
	}
}
