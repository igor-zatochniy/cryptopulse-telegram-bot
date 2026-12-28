//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// pollingTelegram відповідає як справжній: при встановленому webhook дає 409, підтверджені через offset updates більше не віддає.
type pollingTelegram struct {
	mu          sync.Mutex
	webhook     bool
	dropPending string
	updates     []map[string]any
	offset      int
}

func (p *pollingTelegram) handle(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	w.Header().Set("Content-Type", "application/json")
	switch method {
	case "getMe":
		writeTelegramJSON(w, map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "first_name": "x", "username": "x_bot"}})
	case "deleteWebhook":
		p.mu.Lock()
		p.webhook, p.dropPending = false, r.FormValue("drop_pending_updates")
		p.mu.Unlock()
		writeTelegramJSON(w, map[string]any{"ok": true, "result": true})
	case "getUpdates":
		offset, _ := strconv.Atoi(r.FormValue("offset"))
		p.mu.Lock()
		p.offset = offset
		blocked := p.webhook
		pending := make([]map[string]any, 0)
		for _, update := range p.updates {
			if update["update_id"].(int) >= offset {
				pending = append(pending, update)
			}
		}
		p.mu.Unlock()
		if blocked {
			writeTelegramJSON(w, map[string]any{"ok": false, "error_code": 409, "description": "Conflict: webhook is active"})
			return
		}
		if len(pending) == 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		writeTelegramJSON(w, map[string]any{"ok": true, "result": pending})
	default:
		writeTelegramJSON(w, map[string]any{"ok": true, "result": true})
	}
}

func newPollingApp(t *testing.T, telegram *pollingTelegram) *App {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(telegram.handle))
	t.Cleanup(server.Close)
	bot, err := tgbotapi.NewBotAPIWithClient("1:x", server.URL+"/bot%s/%s", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return newIntegrationApp(t, setupIntegrationDB(t), bot)
}

func pollingMessage(id int, chatType, text string) map[string]any {
	return map[string]any{"update_id": id, "message": map[string]any{
		"message_id": id, "date": 1, "text": text, "chat": map[string]any{"id": 700, "type": chatType},
	}}
}

func TestIntegrationPollingTakesOverFromTheWebhookAndLosesNothing(t *testing.T) {
	telegram := &pollingTelegram{webhook: true, updates: []map[string]any{
		pollingMessage(501, "private", "btc 70000"),
		pollingMessage(502, "group", "hello"),
		{"update_id": 503, "message": "not an object"},
		pollingMessage(504, "private", "/start"),
	}}
	a := newPollingApp(t, telegram)

	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		a.startTelegramPolling(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		telegram.mu.Lock()
		offset := telegram.offset
		telegram.mu.Unlock()
		if offset == 505 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("offset = %d, want 505", offset)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("polling does not stop with the process")
	}

	if age := time.Since(time.Unix(0, a.polledAt.Load())); age > 10*time.Second {
		t.Errorf("the last answer of getUpdates is %s old: the health signal would call Telegram silent", age)
	}
	if telegram.dropPending != "false" {
		t.Errorf("drop_pending_updates = %q: messages sent during the switch would be lost", telegram.dropPending)
	}
	var saved string
	if err := a.db.QueryRow(`SELECT string_agg(update_id::text, ',' ORDER BY update_id) FROM telegram_updates`).Scan(&saved); err != nil || saved != "501,504" {
		t.Errorf("saved updates = %q, error = %v", saved, err)
	}
}

func TestIntegrationPollingDoesNotConfirmAnUpdateThatWasNotSaved(t *testing.T) {
	telegram := &pollingTelegram{updates: []map[string]any{
		pollingMessage(601, "group", "hello"),
		pollingMessage(602, "private", "/start"),
	}}
	a := newPollingApp(t, telegram)
	broken := newIntegrationApp(t, setupIntegrationDB(t), a.bot)
	if err := broken.db.Close(); err != nil {
		t.Fatal(err)
	}

	offset, err := broken.pollTelegramUpdates(t.Context(), a.bot, 0)
	if err == nil || offset != 602 {
		t.Fatalf("offset = %d, error = %v; the unsaved update 602 must be delivered again", offset, err)
	}
	if offset, err = a.pollTelegramUpdates(t.Context(), a.bot, offset); err != nil || offset != 603 {
		t.Fatalf("offset = %d, error = %v after the database is back", offset, err)
	}
	var payload []byte
	if err := a.db.QueryRow(`SELECT payload FROM telegram_updates WHERE update_id = 602`).Scan(&payload); err != nil || !json.Valid(payload) {
		t.Fatalf("update 602 is not saved: %v", err)
	}
}
