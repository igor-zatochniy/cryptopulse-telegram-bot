//go:build integration

package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

// Натискання проходить дві черги в БД. Без сигналів відповідь чекала б опитування щонайменше 2 секунди.
func TestIntegrationButtonPressIsAnsweredWithoutWaitingForPolling(t *testing.T) {
	db := setupIntegrationDB(t)
	bot, telegram := newFakeTelegramBotWithServer(t, nil)
	app := newIntegrationApp(t, db, bot)
	app.updateSignals, app.replySignal = newSignals(workers.DefaultTelegramUpdateWorkerCount), newSignals(1)[0]

	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	for id := range workers.DefaultTelegramUpdateWorkerCount {
		running.Add(1)
		go app.updateWorkerPartition(ctx, &running, id, workers.DefaultTelegramUpdateWorkerCount)
	}
	for range workers.TelegramReplyWorkerCount {
		running.Add(1)
		go app.replyWorker(ctx, &running)
	}
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
	time.Sleep(300 * time.Millisecond) // обробники вже перевірили порожні черги й чекають

	for press := 1; press <= 3; press++ {
		started := time.Now()
		saveIntegrationTelegramUpdate(t, app, tgbotapi.Update{UpdateID: 91000 + press, CallbackQuery: &tgbotapi.CallbackQuery{
			ID: "press", Data: "settings_menu",
			Message: &tgbotapi.Message{MessageID: 5, Date: 1, Text: "x", Chat: &tgbotapi.Chat{ID: int64(4000 + press), Type: "private"}},
		}})
		for telegram.callCount("editMessageText") < press {
			if time.Since(started) > 1500*time.Millisecond {
				t.Fatalf("press %d is not answered in 1.5 s", press)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestIntegrationFiredAlertIsSentWithoutWaitingForPolling(t *testing.T) {
	a, db, telegram := newCardApp(t)
	a.alertSignal = newSignals(1)[0]
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	for range workers.NotificationWorkerCount {
		running.Add(1)
		go a.alertWorker(ctx, &running)
	}
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
	time.Sleep(300 * time.Millisecond)

	tapButtonForTest(t, a, 1, 5, "alerts_set_BTC_65388_59160")
	requireSQL(t, db, `INSERT INTO price_alert_crossings (alert_id, price, observed_at) SELECT id, 66000, NOW() FROM price_alerts`)
	started := time.Now()
	a.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}
	a.fetchAndCachePrices(ctx)
	for len(telegram.take()) == 0 {
		if time.Since(started) > 1500*time.Millisecond {
			t.Fatal("alert is not sent in 1.5 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
