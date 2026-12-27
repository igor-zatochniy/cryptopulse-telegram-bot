//go:build integration

package app

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

// fakeBinanceStream роздає підготовлені свічки кожному з'єднанню по черзі й за потреби закриває його.
type fakeBinanceStream struct {
	url         string
	connections chan *websocket.Conn
}

func newFakeBinanceStream(t *testing.T) *fakeBinanceStream {
	t.Helper()
	stream := &fakeBinanceStream{connections: make(chan *websocket.Conn, 8)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != priceStreamURL("") {
			t.Errorf("unexpected stream request %s", r.URL)
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept stream: %v", err)
			return
		}
		stream.connections <- conn
		<-conn.CloseRead(context.Background()).Done()
	}))
	t.Cleanup(server.Close)
	stream.url = "ws" + strings.TrimPrefix(server.URL, "http")
	return stream
}

func (s *fakeBinanceStream) next(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case conn := <-s.connections:
		return conn
	case <-time.After(5 * time.Second):
		t.Fatal("bot did not connect to the price stream")
		return nil
	}
}

func sendCandleForTest(t *testing.T, conn *websocket.Conn, symbol, high, low, last string) {
	t.Helper()
	const start = int64(1798403448000)
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(candleMessage(symbol, start, start+1050, high, low, last))); err != nil {
		t.Fatal(err)
	}
}

func runForTest(t *testing.T, runs ...func(ctx context.Context)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	for _, run := range runs {
		running.Go(func() { run(ctx) })
	}
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
}

// setAlertsForTest ставить рівні $65 388 і $59 160 так, ніби їх поставили годину тому.
func setAlertsForTest(t *testing.T, a *App, db *sql.DB) {
	t.Helper()
	tapButtonForTest(t, a, 1, 5, "alerts_both_BTC_65388_59160")
	requireSQL(t, db, `UPDATE price_alerts SET created_at = created_at - INTERVAL '1 hour', base_price_at = base_price_at - INTERVAL '1 hour'`)
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active'`)
}

func eventuallyForTest(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for started := time.Now(); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Since(started) > limit {
			t.Fatalf("%s did not happen in %v", what, limit)
		}
	}
}

// Ціна торкнулася рівня на мить і повернулася: окреме опитування цього не побачило б.
func TestIntegrationStreamSendsAlertOnBriefTouch(t *testing.T) {
	a, db, telegram := newCardApp(t)
	a.alertSignal = newSignals(1)[0]
	stream := newFakeBinanceStream(t)
	a.priceStreamHosts = []string{stream.url}
	setAlertsForTest(t, a, db)
	runForTest(t, a.startPriceStream, func(ctx context.Context) {
		var running sync.WaitGroup
		for range workers.NotificationWorkerCount {
			running.Add(1)
			go a.alertWorker(ctx, &running)
		}
		running.Wait()
	})

	conn := stream.next(t)
	sendCandleForTest(t, conn, "BTCUSDT", "65387", "62270", "62300")
	eventuallyForTest(t, time.Second, "price update", func() bool {
		entry, _ := a.priceCache.Load("BTCUSDT")
		return entry.Current == 62300
	})
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM notification_jobs`)

	time.Sleep(300 * time.Millisecond) // обробники вже перевірили порожню чергу й чекають на сигнал
	sendCandleForTest(t, conn, "BTCUSDT", "65390", "62270", "62310")
	eventuallyForTest(t, 1500*time.Millisecond, "alert message", func() bool { return len(telegram.take()) > 0 })
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'triggered' AND trigger_price = 65390 AND target_price = 65388`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alerts WHERE status = 'active' AND target_price = 59160`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE kind = 'price_alert'`)
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM price_alert_crossings`)
}

func TestIntegrationStreamReconnectsAndUsesSecondHost(t *testing.T) {
	a, _ := newOneTapApp(t)
	broken := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(broken.Close)
	stream := newFakeBinanceStream(t)
	a.priceStreamHosts = []string{"ws" + strings.TrimPrefix(broken.URL, "http"), stream.url}
	runForTest(t, a.startPriceStream)

	for i, price := range []string{"62001", "62002"} {
		conn := stream.next(t)
		sendCandleForTest(t, conn, "BTCUSDT", price, price, price)
		eventuallyForTest(t, time.Second, "price from connection "+price, func() bool {
			entry, _ := a.priceCache.Load("BTCUSDT")
			return entry.Current == 62001+float64(i)
		})
		if err := conn.Close(websocket.StatusGoingAway, "24 hours"); err != nil {
			t.Log(err)
		}
	}
}

func TestIntegrationStreamIgnoresTradesBeforeAlertCreation(t *testing.T) {
	a, db := newOneTapApp(t)
	tapButtonForTest(t, a, 1, 5, "alerts_set_BTC_65388_59160")
	touch := func() bool {
		crossed, err := a.capturePriceCandles(context.Background(),
			[]priceCandle{{Symbol: "BTCUSDT", High: 65400, Low: 62000, Close: 62300, Span: time.Second, ReceivedAt: time.Now()}})
		if err != nil {
			t.Fatal(err)
		}
		return crossed
	}
	if touch() {
		t.Fatal("a second that began before the alert fired it")
	}
	requireSQL(t, db, `UPDATE price_alerts SET created_at = created_at - INTERVAL '3 seconds', base_price_at = base_price_at - INTERVAL '3 seconds'`)
	if !touch() {
		t.Fatal("a second that began after the alert did not fire it")
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM price_alert_crossings WHERE price = 65400`)
}

func TestIntegrationStreamKeepsFirstTouchInBothDirections(t *testing.T) {
	a, db := newOneTapApp(t)
	setAlertsForTest(t, a, db)
	at := time.Now()
	candles := []priceCandle{
		{Symbol: "ETHUSDT", High: 70000, Low: 1, Close: 1700, Span: time.Second, ReceivedAt: at},
		{Symbol: "BTCUSDT", High: 65390, Low: 62000, Close: 62300, Span: time.Second, ReceivedAt: at},
		{Symbol: "BTCUSDT", High: 65500, Low: 59100, Close: 60000, Span: time.Second, ReceivedAt: at},
		{Symbol: "BTCUSDT", High: 60000, Low: 59000, Close: 59900, Span: time.Second, ReceivedAt: at},
	}
	if crossed, err := a.capturePriceCandles(context.Background(), candles); err != nil || !crossed {
		t.Fatalf("capture: %v, %v", crossed, err)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM price_alert_crossings AS pc JOIN price_alerts AS pa ON pa.id = pc.alert_id
		WHERE (pa.target_price = 65388 AND pc.price = 65390) OR (pa.target_price = 59160 AND pc.price = 59100)`)
	if entry, _ := a.priceCache.Load("BTCUSDT"); entry.Current != 59900 {
		t.Fatalf("cached price = %v", entry.Current)
	}
	// Необроблений перетин нагадує про себе з кожною наступною свічкою.
	if crossed, err := a.capturePriceCandles(context.Background(), candles[:1]); err != nil || !crossed {
		t.Fatalf("pending crossing is forgotten: %v, %v", crossed, err)
	}
	if n, err := a.processPriceAlertCrossings(context.Background()); n != 2 || err != nil {
		t.Fatalf("process: %d, %v", n, err)
	}
	if crossed, err := a.capturePriceCandles(context.Background(), candles); err != nil || crossed {
		t.Fatalf("fired alerts are captured again: %v, %v", crossed, err)
	}
}

func TestIntegrationStreamTouchSurvivesDatabaseFailure(t *testing.T) {
	a, db := newOneTapApp(t)
	setAlertsForTest(t, a, db)
	candles := make(chan priceCandle, priceCandleBuffer)
	runForTest(t, func(ctx context.Context) { a.storePriceCandles(ctx, candles) })

	requireSQL(t, db, `ALTER TABLE price_alert_crossings RENAME TO unavailable`)
	candles <- priceCandle{Symbol: "BTCUSDT", High: 65390, Low: 62000, Close: 62300, Span: time.Second, ReceivedAt: time.Now()}
	time.Sleep(200 * time.Millisecond)
	if entry, _ := a.priceCache.Load("BTCUSDT"); entry.Current != 62274 {
		t.Fatalf("cache accepted a candle that was not checked: %v", entry.Current)
	}
	requireSQL(t, db, `ALTER TABLE unavailable RENAME TO price_alert_crossings`)
	candles <- priceCandle{Symbol: "BTCUSDT", High: 62310, Low: 62300, Close: 62305, Span: time.Second, ReceivedAt: time.Now()}
	eventuallyForTest(t, 3*time.Second, "alert after recovery", func() bool {
		var jobs int
		if err := db.QueryRow(`SELECT COUNT(*) FROM notification_jobs WHERE kind = 'price_alert'`).Scan(&jobs); err != nil {
			t.Fatal(err)
		}
		return jobs == 1
	})
}

func TestIntegrationStreamedPricesAreNotRequestedAgain(t *testing.T) {
	a, db := newOneTapApp(t)
	var mu sync.Mutex
	var requested []string
	mockSuccessfulQuotes(a, "101")
	quotes := a.httpClient.Transport
	a.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		requested = append(requested, r.URL.Query().Get("symbol"))
		return quotes.RoundTrip(r)
	})}
	if _, err := a.capturePriceCandles(context.Background(), []priceCandle{
		{Symbol: "BTCUSDT", High: 62500, Low: 62400, Close: 62450, Span: time.Second, ReceivedAt: time.Now()},
		{Symbol: "ETHUSDT", High: 1700, Low: 1700, Close: 1700, Span: time.Second, ReceivedAt: time.Now().Add(-priceStreamFreshness)},
	}); err != nil {
		t.Fatal(err)
	}
	a.fetchAndCachePrices(context.Background())
	slices.Sort(requested)
	if want := []string{"BNBUSDT", "ETHUSDT", "SOLUSDT"}; !slices.Equal(requested, want) {
		t.Fatalf("requested %v, want %v", requested, want)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM market_prices WHERE symbol = 'BTCUSDT' AND price = 62450`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM market_prices WHERE symbol = 'ETHUSDT' AND price = 101`)
}

func TestIntegrationStreamUpdatesPricesWhenAlertsAreDisabled(t *testing.T) {
	a, db := newOneTapApp(t)
	setAlertsForTest(t, a, db)
	a.priceAlertsEnabled = false
	crossed, err := a.capturePriceCandles(context.Background(),
		[]priceCandle{{Symbol: "BTCUSDT", High: 65400, Low: 62000, Close: 65000, Span: time.Second, ReceivedAt: time.Now()}})
	if err != nil || crossed {
		t.Fatalf("capture: %v, %v", crossed, err)
	}
	if entry, _ := a.priceCache.Load("BTCUSDT"); entry.Current != 65000 {
		t.Fatalf("cached price = %v", entry.Current)
	}
}
