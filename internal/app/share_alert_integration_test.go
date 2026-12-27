//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func inlineAnswerForTest(t *testing.T, a *App, telegram *photoTelegram, updateID int, userID int64, query string) []map[string]any {
	t.Helper()
	payload, err := json.Marshal(tgbotapi.Update{UpdateID: updateID, InlineQuery: &tgbotapi.InlineQuery{
		ID: "q", From: &tgbotapi.User{ID: userID}, Query: query,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if code := sendWebhookForTest(t, a, string(payload)); code != http.StatusOK {
		t.Fatalf("webhook status %d", code)
	}
	a.producerWG.Wait()
	telegram.mu.Lock()
	defer telegram.mu.Unlock()
	if len(telegram.inline) != 1 {
		t.Fatalf("inline answers: %q", telegram.inline)
	}
	var results []map[string]any
	if err := json.Unmarshal([]byte(telegram.inline[0]), &results); err != nil {
		t.Fatal(err)
	}
	telegram.inline = nil
	return results
}

func TestIntegrationFiredAlertIsSharedAsACard(t *testing.T) {
	a, db, telegram := newBurstApp(t)
	a.bot.Self.SupportsInlineQueries = true
	fireForTest(t, a, "ETHUSDT", 1610)
	deliverAllNotificationsForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || !strings.Contains(calls[0].markup, `"switch_inline_query":"alert 2"`) {
		t.Fatalf("alert: %+v", calls)
	}

	results := inlineAnswerForTest(t, a, telegram, 900, 5, "alert 2")
	if len(results) != 1 || results[0]["type"] != "photo" || results[0]["photo_file_id"] != "card-501" ||
		!strings.HasPrefix(results[0]["caption"].(string), "*ETH −5%. Опустився до $1 615*\nCryptoPulse") {
		t.Fatalf("results: %+v", results)
	}
	markup, _ := json.Marshal(results[0]["reply_markup"])
	var keyboard struct {
		Rows [][]struct{ Text, URL string } `json:"inline_keyboard"`
	}
	if err := json.Unmarshal(markup, &keyboard); err != nil || keyboard.Rows[0][0].Text != "Стежити за ETH теж" {
		t.Fatalf("friend keyboard %s: %v", markup, err)
	}
	link, err := url.Parse(keyboard.Rows[0][0].URL)
	if err != nil {
		t.Fatal(err)
	}

	// Чужий, неіснуючий і випадковий запити нічого не показують і не потрапляють у чергу.
	for i, query := range []struct {
		user int64
		text string
	}{{6, "alert 2"}, {5, "alert 1"}, {5, "alert 99"}, {5, "привіт"}, {5, ""}} {
		if results := inlineAnswerForTest(t, a, telegram, 901+i, query.user, query.text); len(results) != 0 {
			t.Errorf("%+v: %+v", query, results)
		}
	}
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM telegram_updates WHERE update_id >= 900`)

	// Друг одразу бачить рівні тієї самої монети й отримує подарунок.
	friend := sendCommandForTest(t, a, telegram, 950, 77, "/start "+link.Query().Get("start"))
	if len(friend) != 1 || !strings.HasPrefix(friend[0].text, "*Друг подарував тобі 5 місць*") || !strings.Contains(friend[0].markup, "• ETH") {
		t.Fatalf("friend: %+v", friend)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM chat_sources WHERE chat_id = 77 AND source = 'friend' AND invited_by = 5`)
}

func TestIntegrationShareWithoutInlineModeSendsALink(t *testing.T) {
	a, _, telegram := newBurstApp(t)
	fireForTest(t, a, "BTCUSDT", 59100)
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if len(calls) != 1 || !strings.Contains(calls[0].markup, "https://t.me/share/url?") || !strings.Contains(calls[0].markup, "_btc") {
		t.Fatalf("alert: %+v", calls)
	}

	// У групі пересилати не потрібно.
	processAlertCommandForTest(t, a, 400, -5, "/alerts SOL -5")
	fireGroup := func() []telegramCall {
		if n, err := evaluatePriceAlertQuoteForTest(a, "SOLUSDT", 56.9); n != 2 || err != nil {
			t.Fatalf("fire: %d, %v", n, err)
		}
		deliverAllRepliesForTest(t, a)
		telegram.take()
		deliverAllNotificationsForTest(t, a)
		return telegram.take()
	}
	for _, call := range fireGroup() {
		if strings.Contains(call.text, "SOL −5%") && strings.Contains(call.markup, "share/url") {
			t.Errorf("group alert has a share button: %+v", call)
		}
	}
}

func TestIntegrationInlineQueriesAreLimited(t *testing.T) {
	a, _, telegram := newBurstApp(t)
	a.inlineQueries.Store(maxInlineQueries)
	a.acceptInlineQuery(context.Background(), &tgbotapi.InlineQuery{ID: "q", From: &tgbotapi.User{ID: 5}})
	a.inlineQueries.Store(0)
	a.stopAcceptingProducers()
	a.acceptInlineQuery(context.Background(), &tgbotapi.InlineQuery{ID: "q", From: &tgbotapi.User{ID: 5}})
	a.producerWG.Wait()
	if len(telegram.inline) != 0 {
		t.Fatalf("answered: %q", telegram.inline)
	}
}
