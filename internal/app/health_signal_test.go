package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type healthTestDatabase struct{ err error }

func (d *healthTestDatabase) Connect(context.Context) (driver.Conn, error) {
	return healthTestConn{}, d.err
}
func (d *healthTestDatabase) Driver() driver.Driver { return nil }

type healthTestConn struct{ driver.Conn }

func (healthTestConn) Close() error { return nil }

func newHealthTestApp(t *testing.T) (*App, *healthTestDatabase) {
	t.Helper()
	database := &healthTestDatabase{}
	db := sql.OpenDB(database)
	db.SetMaxIdleConns(0)
	t.Cleanup(func() { _ = db.Close() })
	return &App{db: db, priceCache: &PriceCache{store: make(map[string]PriceEntry)}}, database
}

func TestCheckHealth(t *testing.T) {
	now := time.Now()
	fresh := func(a *App) {
		for _, coin := range trackedCoins {
			a.priceCache.StoreAt(coin.Symbol, 1, now.Add(-10*time.Second))
		}
		a.polledAt.Store(now.Add(-50 * time.Second).UnixNano())
	}
	old := now.Add(-3 * time.Minute)
	for _, test := range []struct {
		name    string
		change  func(*App, *healthTestDatabase)
		since   time.Duration
		webhook bool
		healthy bool
		problem string
	}{
		{name: "everything works", healthy: true},
		{name: "everything works right after the start", since: 5 * time.Second, healthy: true},
		{name: "nothing is known right after the start", since: 5 * time.Second,
			change: func(a *App, _ *healthTestDatabase) { a.polledAt.Store(0) }},
		{name: "prices never came", problem: "ціни не оновлюються",
			change: func(a *App, _ *healthTestDatabase) { clear(a.priceCache.store) }},
		{name: "one price stands still", problem: "не оновлюється ціна SOL",
			change: func(a *App, _ *healthTestDatabase) { a.priceCache.StoreAt("SOLUSDT", 1, old) }},
		{name: "telegram is silent", problem: healthNoTelegram,
			change: func(a *App, _ *healthTestDatabase) { a.polledAt.Store(old.UnixNano()) }},
		{name: "webhook does not tell about telegram", webhook: true, healthy: true,
			change: func(a *App, _ *healthTestDatabase) { a.polledAt.Store(0) }},
		{name: "the database is the cause", problem: healthNoDatabase,
			change: func(a *App, d *healthTestDatabase) {
				d.err = errors.New("down")
				clear(a.priceCache.store)
			}},
	} {
		t.Run(test.name, func(t *testing.T) {
			application, database := newHealthTestApp(t)
			fresh(application)
			if test.change != nil {
				test.change(application, database)
			}
			since := test.since
			if since == 0 {
				since = time.Hour
			}
			healthy, problem := application.checkHealth(context.Background(), now.Add(-since), now, !test.webhook)
			if healthy != test.healthy || problem != test.problem {
				t.Fatalf("health = %v %q, want %v %q", healthy, problem, test.healthy, test.problem)
			}
		})
	}
}

func TestSendHealthSignal(t *testing.T) {
	var got []string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		w.WriteHeader(status)
	}))
	address := server.URL + "/ping/secret-code"
	ctx := context.Background()
	if err := sendHealthSignal(ctx, server.Client(), address, ""); err != nil {
		t.Fatal(err)
	}
	if err := sendHealthSignal(ctx, server.Client(), address, healthNoDatabase); err != nil {
		t.Fatal(err)
	}
	if want := "GET /ping/secret-code |POST /ping/secret-code/fail " + healthNoDatabase; strings.Join(got, "|") != want {
		t.Fatalf("requests = %q, want %q", got, want)
	}

	status = http.StatusNotFound
	refused := sendHealthSignal(ctx, server.Client(), address, "")
	server.Close()
	unreachable := sendHealthSignal(ctx, server.Client(), address, "")
	invalid := sendHealthSignal(ctx, server.Client(), "https://exa mple/ping/secret-code", "")
	for _, err := range []error{refused, unreachable, invalid} {
		if err == nil || strings.Contains(err.Error(), "secret-code") {
			t.Fatalf("error must exist and must not show the address: %v", err)
		}
	}
}
