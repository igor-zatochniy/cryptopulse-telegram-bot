//go:build integration

package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// chatMenuCall — меню команд, яке бот поставив окремому чату.
type chatMenuCall struct{ scope, commands string }

type telegramCall struct {
	method, text, markup string
	photoBytes           int
	silent               bool
	messageID            string
}

// photoTelegram відповідає як Telegram і запам'ятовує запити; reject повертає тіло помилки або порожній рядок.
type photoTelegram struct {
	mu     sync.Mutex
	calls  []telegramCall
	menus  []chatMenuCall
	inline []string // відповіді на inline-запити
	lastID int      // якщо не 0, кожне нове повідомлення отримує наступний ID
	reject func(method string) string
}

func (s *photoTelegram) handle(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	_ = r.ParseMultipartForm(8 << 20)
	call := telegramCall{method: method, markup: plainSpaces(r.FormValue("reply_markup"))}
	call.text = plainSpaces(r.FormValue("text") + r.FormValue("caption") + r.FormValue("media"))
	call.silent, call.messageID = r.FormValue("disable_notification") == "true", r.FormValue("message_id")
	if r.MultipartForm != nil {
		for _, files := range r.MultipartForm.File {
			file, err := files[0].Open()
			if err == nil {
				data, _ := io.ReadAll(file)
				call.photoBytes = len(data)
				_ = file.Close()
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "answerCallbackQuery":
	case "answerInlineQuery":
		s.inline = append(s.inline, plainSpaces(r.FormValue("results")))
	case "setMyCommands":
		s.menus = append(s.menus, chatMenuCall{r.FormValue("scope"), r.FormValue("commands")})
	default:
		s.calls = append(s.calls, call)
	}
	if s.reject != nil {
		if body := s.reject(method); body != "" {
			_, _ = fmt.Fprint(w, body)
			return
		}
	}
	id, photo := 77, ""
	if s.lastID > 0 {
		s.lastID++
		id = s.lastID
	}
	if call.photoBytes > 0 {
		photo = fmt.Sprintf(`,"photo":[{"file_id":"small"},{"file_id":"card-%d"}]`, id)
	}
	_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"date":1,"chat":{"id":1,"type":"private"}%s}}`, id, photo)
}

func (s *photoTelegram) take() []telegramCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := s.calls
	s.calls = nil
	return calls
}

func newCardApp(t *testing.T) (*App, *sql.DB, *photoTelegram) {
	t.Helper()
	a, db := newOneTapApp(t)
	telegram := &photoTelegram{}
	server := httptest.NewServer(http.HandlerFunc(telegram.handle))
	t.Cleanup(server.Close)
	a.bot.SetAPIEndpoint(server.URL + "/bot%s/%s")
	a.priceCardsEnabled = true
	now := time.Now().UTC()
	for _, coin := range apptelegram.AlertCoins {
		entry, _ := a.priceCache.Load(coin + "USDT")
		a.priceCache.StoreHistory(coin+"USDT", historyForTest(entry.Current, now))
	}
	return a, db, telegram
}

func tapPhotoForTest(t *testing.T, a *App, updateID int, chatID int64, data string) {
	t.Helper()
	update := orderedCallback(updateID, chatID, data)
	update.CallbackQuery.Message.MessageID = buttonMessageID
	update.CallbackQuery.Message.Date = 1
	update.CallbackQuery.Message.Photo = []tgbotapi.PhotoSize{{FileID: "card", Width: 1038, Height: 1023}}
	processOrderedUpdateForTest(t, a, update)
}

func TestIntegrationCardFollowsTheWholeAlertFlow(t *testing.T) {
	a, db, telegram := newCardApp(t)
	plain := map[string]bool{"levels": true, "undo": true} // Вибір рівня: підказувати нічого.
	step := func(name, method, text, markup string, photo bool) {
		t.Helper()
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 || calls[0].method != method || !strings.Contains(calls[0].text, text) ||
			!strings.Contains(calls[0].markup, markup) || (calls[0].photoBytes > 10000) != photo {
			t.Fatalf("%s: %+v", name, calls)
		}
		// Колір кнопки має дійти в кожному виді запиту: нове фото, текст, заміна картинки й підпису.
		if colored := strings.Contains(calls[0].markup, `"style":"primary"`); colored == plain[name] {
			t.Errorf("%s: blue button = %v: %s", name, colored, calls[0].markup)
		}
	}

	processOrderedUpdateForTest(t, a, commandUpdateWithID(1, 900, "/start"))
	// Попередня версія коду бачить у черзі звичайне текстове повідомлення з усіма цінами.
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM telegram_replies
		WHERE operation = 'send_message' AND card IS NOT NULL AND message_text LIKE '%BTC зараз%' AND NOT photo_message`)
	step("start", "sendPhoto", "Написати, коли BTC зрушить на 5%?", "alerts_set_BTC_65388_59160", true)

	tapPhotoForTest(t, a, 2, 900, "alerts_coin_ETH")
	step("levels", "editMessageMedia", "За яким рівнем стежити?", "• ETH", true)
	tapPhotoForTest(t, a, 3, 900, "alerts_set_BTC_65388_59160")
	step("created", "editMessageMedia", "Готово. Графіки можна закрити", "alerts_undo_BTC_1", true)
	tapPhotoForTest(t, a, 4, 900, "alerts_list")
	step("my alerts", "editMessageMedia", `*До рівня BTC ще 5%*\n1 з 10 алертів`, "alerts_del_1", true)
	tapPhotoForTest(t, a, 40, 900, "alerts_del_1")
	step("removed", "editMessageMedia", "BTC прибрано. Можна повернути", "alerts_back_1", true)
	tapPhotoForTest(t, a, 41, 900, "alerts_back_1")
	step("restored", "editMessageMedia", "BTC повернуто. Стежу далі", "alerts_del_1", true)
	// Без свіжої ціни відстань невідома: список надходить текстом, а чужа картка не змінюється.
	entry, _ := a.priceCache.Load("BTCUSDT")
	a.priceCache.StoreAt("BTCUSDT", entry.Current, entry.UpdatedAt.Add(-2*time.Minute))
	tapPhotoForTest(t, a, 42, 900, "alerts_list")
	step("stale list is a separate message", "sendMessage", "*Мої алерти*", "alerts_del_1", false)
	a.priceCache.StoreAt("BTCUSDT", entry.Current, entry.UpdatedAt)
	tapPhotoForTest(t, a, 5, 900, "alerts_undo_BTC_1")
	step("undo", "editMessageMedia", "Скасовано", "alerts_set_BTC_65388_59160", true)
	tapPhotoForTest(t, a, 6, 900, "alerts_unknown")
	step("hint under the card", "editMessageCaption", "Не зрозумів рівень", "alerts_coin_BTC", false)

	// Текстове повідомлення, наприклад від попередньої версії, отримує картку на своєму місці.
	tapButtonForTest(t, a, 7, 900, "alerts_home")
	step("text becomes a card", "editMessageMedia", "Написати, коли BTC", "alerts_both_BTC", true)

	a.priceCardsEnabled = false
	tapPhotoForTest(t, a, 8, 900, "alerts_home")
	step("cards disabled", "editMessageCaption", "BTC зараз $62 274", "alerts_both_BTC", false)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(9, 900, "/start"))
	step("cards disabled for new messages", "sendMessage", "BTC зараз $62 274", "alerts_both_BTC", false)
}

func TestIntegrationEmptyAlertsOfferTheFirstOne(t *testing.T) {
	a, _, telegram := newCardApp(t)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(50, 905, "/alerts"))
	deliverAllRepliesForTest(t, a)
	calls := telegram.take()
	if len(calls) != 1 || calls[0].method != "sendPhoto" || !strings.HasPrefix(calls[0].text, "*Поки що жодного алерта*") ||
		!strings.Contains(calls[0].text, "Написати, коли BTC зрушить на 5%?") || !strings.Contains(calls[0].markup, "alerts_set_BTC_65388_59160") {
		t.Fatalf("empty alerts: %+v", calls)
	}
}

func TestIntegrationRejectedCardIsDeliveredAsText(t *testing.T) {
	a, db, telegram := newCardApp(t)
	telegram.reject = func(method string) string {
		if method == "sendPhoto" || method == "editMessageMedia" {
			return `{"ok":false,"error_code":400,"description":"Bad Request: not enough rights to send photos to the chat"}`
		}
		return ""
	}
	processOrderedUpdateForTest(t, a, commandUpdateWithID(20, 901, "/start"))
	deliverAllRepliesForTest(t, a)
	calls := telegram.take()
	if len(calls) != 2 || calls[1].method != "sendMessage" || !strings.Contains(calls[1].text, "BTC зараз $62 274") ||
		!strings.Contains(calls[1].markup, "alerts_set_BTC") {
		t.Fatalf("start fallback: %+v", calls)
	}
	assertTelegramReplyState(t, db, 20, "sent", 1)

	tapButtonForTest(t, a, 21, 901, "alerts_both_BTC_65388_59160")
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 2 || calls[1].method != "editMessageText" || !strings.Contains(calls[1].text, "Готово") {
		t.Fatalf("edit fallback: %+v", calls)
	}

	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 65412); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	deliverAllNotificationsForTest(t, a)
	if calls := telegram.take(); len(calls) != 2 || calls[1].method != "sendMessage" || !strings.Contains(calls[1].text, "Дійшов до $65 388") {
		t.Fatalf("alert fallback: %+v", calls)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'sent' AND attempts = 1`)
}

func TestIntegrationTriggeredAlertIsSentAsCard(t *testing.T) {
	a, db, telegram := newCardApp(t)
	tapButtonForTest(t, a, 30, 902, "alerts_both_BTC_65388_59160")
	deliverAllRepliesForTest(t, a)
	telegram.take()
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 65412); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE card->'card'->>'kind' = 'triggered'
		AND (card->'card'->>'price')::numeric = 65412 AND message_text LIKE '%BTC +5%'`)

	// Тимчасова помилка повторює ту саму картку, навіть якщо історія цін уже зникла з пам'яті.
	telegram.reject = func(string) string {
		return `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`
	}
	job, err := a.claimPendingNotificationJob(context.Background())
	if err != nil || job == nil {
		t.Fatalf("claim: %v, %v", job, err)
	}
	a.processNotificationJob(context.Background(), *job)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'pending' AND attempts = 1`)
	telegram.reject = nil
	telegram.take()
	a.priceCache = &PriceCache{store: make(map[string]PriceEntry)}
	requireSQL(t, db, `UPDATE notification_jobs SET next_attempt_at = NOW()`)
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if len(calls) != 1 || calls[0].method != "sendPhoto" || calls[0].photoBytes < 10000 ||
		!strings.Contains(calls[0].text, "BTC +5%. Дійшов до $65 388") || !strings.Contains(calls[0].markup, "Далі $68 683") {
		t.Fatalf("alert card: %+v", calls)
	}
}

func TestIntegrationBlockedBotStopsCardDelivery(t *testing.T) {
	a, db, telegram := newCardApp(t)
	telegram.reject = func(string) string {
		return `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	}
	processOrderedUpdateForTest(t, a, commandUpdateWithID(40, 903, "/start"))
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || calls[0].method != "sendPhoto" {
		t.Fatalf("blocked chat still received %+v", calls)
	}
	assertTelegramReplyState(t, db, 40, "failed", 1)
}
