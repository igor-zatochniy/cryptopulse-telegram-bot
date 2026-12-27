package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/coder/websocket"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
)

const (
	// Binance надсилає свічку кожної монети щосекунди, навіть без угод, тому тиша означає обрив.
	priceStreamReadTimeout = 10 * time.Second
	// Поки свічки монети не старші за цей час, окремий запит її ціни не потрібен.
	priceStreamFreshness   = 5 * time.Second
	priceStreamMinDelay    = time.Second
	priceStreamMaxDelay    = 30 * time.Second
	priceStreamStoreRetry  = time.Second
	priceStreamStoreBudget = 2 * time.Second
	// Запас на дорогу від Binance: рівень, поставлений щойно, не мають запускати угоди, які були до нього.
	priceCandleMargin = time.Second
	priceCandleBuffer = 256
)

// Другий сервер віддає ті самі ринкові дані й потрібен, коли перший недоступний.
var binanceStreamHosts = []string{"wss://stream.binance.com:9443", "wss://data-stream.binance.vision"}

// priceCandle — найвища, найнижча й остання ціна монети за одну секунду торгів.
type priceCandle struct {
	Symbol           string
	High, Low, Close float64
	// Span — час від початку секунди до відправлення свічки за годинником Binance.
	Span       time.Duration
	ReceivedAt time.Time
}

// age — скільки часу могло минути від найранішої угоди у свічці. Годинники Binance і сервера не порівнюються:
// вони можуть розходитися, а різниця двох моментів на одному годиннику завжди правильна.
func (c priceCandle) age(now time.Time) time.Duration {
	return c.Span + priceCandleMargin + now.Sub(c.ReceivedAt)
}

// startPriceStream тримає з'єднання з Binance. Binance закриває його щонайменше раз на добу, тому обрив — звичайна
// подія: доки зв'язку немає, ціни запитує startPriceTicker.
func (a *App) startPriceStream(ctx context.Context) {
	candles := make(chan priceCandle, priceCandleBuffer)
	stored := make(chan struct{})
	go func() {
		defer close(stored)
		a.storePriceCandles(ctx, candles)
	}()
	defer func() { <-stored }()

	hosts := a.priceStreamHosts
	if len(hosts) == 0 {
		hosts = binanceStreamHosts
	}
	failures := 0
	for {
		received, err := a.readPriceStream(ctx, hosts[failures%len(hosts)], candles)
		if ctx.Err() != nil {
			slog.Info("price stream stopped")
			return
		}
		if received {
			failures = 0
			appmetrics.PriceStreamConnectionsTotal.WithLabelValues("closed").Inc()
			slog.Info("price stream closed, reconnecting", "reason", err)
		} else {
			failures++
			appmetrics.PriceStreamConnectionsTotal.WithLabelValues("failed").Inc()
			slog.Warn("price stream is unavailable, prices are polled", "attempt", failures, "error", err)
		}
		select {
		case <-time.After(priceStreamDelay(failures)):
		case <-ctx.Done():
			return
		}
	}
}

func priceStreamDelay(failures int) time.Duration {
	return min(priceStreamMinDelay<<min(max(failures-1, 0), 10), priceStreamMaxDelay)
}

func priceStreamURL(host string) string {
	streams := make([]string, len(trackedCoins))
	for i, coin := range trackedCoins {
		streams[i] = strings.ToLower(coin.Symbol) + "@kline_1s"
	}
	return host + "/stream?streams=" + strings.Join(streams, "/")
}

// readPriceStream читає свічки, доки з'єднання живе, і повідомляє, чи надійшла хоча б одна.
func (a *App) readPriceStream(ctx context.Context, host string, candles chan<- priceCandle) (bool, error) {
	conn, response, err := websocket.Dial(ctx, priceStreamURL(host), &websocket.DialOptions{HTTPClient: a.httpClient})
	if response != nil && response.Body != nil {
		defer response.Body.Close()
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.CloseNow() }()

	received := false
	for {
		readCtx, cancel := context.WithTimeout(ctx, priceStreamReadTimeout)
		_, message, err := conn.Read(readCtx)
		cancel()
		if err != nil {
			return received, err
		}
		candle, ok, err := parsePriceCandle(message, time.Now())
		if err != nil {
			return received, err
		}
		if !ok {
			continue
		}
		if !received {
			received = true
			appmetrics.PriceStreamConnectionsTotal.WithLabelValues("opened").Inc()
			slog.Info("price stream is live", "host", host)
		}
		select {
		case candles <- candle:
		case <-ctx.Done():
			return received, ctx.Err()
		}
	}
}

// parsePriceCandle повертає false для службових повідомлень Binance.
func parsePriceCandle(message []byte, receivedAt time.Time) (priceCandle, bool, error) {
	// encoding/json не розрізняє регістр ключів, тому поруч із потрібними полями названо й ті, що від них
	// відрізняються лише регістром: інакше T перезаписало б t.
	var event struct {
		Data struct {
			Type   string `json:"e"`
			SentAt int64  `json:"E"`
			Symbol string `json:"s"`
			Candle struct {
				StartedAt int64  `json:"t"`
				EndsAt    int64  `json:"T"`
				High      string `json:"h"`
				Low       string `json:"l"`
				LastTrade int64  `json:"L"`
				Close     string `json:"c"`
			} `json:"k"`
		} `json:"data"`
	}
	if err := json.Unmarshal(message, &event); err != nil {
		return priceCandle{}, false, fmt.Errorf("decode price candle: %w", err)
	}
	if event.Data.Type != "kline" {
		return priceCandle{}, false, nil
	}
	if _, ok := alertSymbol(event.Data.Symbol); !ok {
		return priceCandle{}, false, fmt.Errorf("unexpected symbol %q in price stream", event.Data.Symbol)
	}
	high, highErr := parseMarketPrice(event.Data.Candle.High)
	low, lowErr := parseMarketPrice(event.Data.Candle.Low)
	last, lastErr := parseMarketPrice(event.Data.Candle.Close)
	if err := errors.Join(highErr, lowErr, lastErr); err != nil {
		return priceCandle{}, false, fmt.Errorf("parse price candle: %w", err)
	}
	span := time.Duration(event.Data.SentAt-event.Data.Candle.StartedAt) * time.Millisecond
	if low > high || last < low || last > high || span < 0 || span > priceFreshnessLimit {
		return priceCandle{}, false, errors.New("price candle is inconsistent")
	}
	return priceCandle{Symbol: event.Data.Symbol, High: high, Low: low, Close: last, Span: span, ReceivedAt: receivedAt}, true, nil
}

// storePriceCandles перевіряє рівні за кожною свічкою. Якщо БД недоступна, свічки чекають на повтор:
// коротке торкання рівня не губиться.
func (a *App) storePriceCandles(ctx context.Context, candles <-chan priceCandle) {
	var batch []priceCandle
	for {
		select {
		case candle := <-candles:
			batch = append(batch, candle)
		case <-ctx.Done():
			return
		}
		for len(candles) > 0 {
			batch = append(batch, <-candles)
		}
		if batch = freshCandles(batch, time.Now()); len(batch) == 0 {
			continue
		}
		crossed, err := a.capturePriceCandles(ctx, batch)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			appmetrics.DBOperationsTotal.WithLabelValues("price_candles", "error").Inc()
			slog.Error("failed to check price candles", "candles", len(batch), "error", err)
			select {
			case <-time.After(priceStreamStoreRetry):
			case <-ctx.Done():
				return
			}
			continue
		}
		batch = batch[:0]
		if crossed {
			a.deliverPriceAlertCrossings(ctx)
		}
	}
}

func freshCandles(candles []priceCandle, now time.Time) []priceCandle {
	fresh := candles[:0]
	for _, candle := range candles {
		if candle.age(now) < priceFreshnessLimit {
			fresh = append(fresh, candle)
		}
	}
	return fresh
}

// capturePriceCandles записує перетини, оновлює кеш цін і повідомляє, чи є необроблені перетини.
// Без перетинів запит лише читає, тому перевірка щосекунди не навантажує БД.
func (a *App) capturePriceCandles(ctx context.Context, candles []priceCandle) (bool, error) {
	now := time.Now()
	symbols := make([]string, len(candles))
	highs := make([]float64, len(candles))
	lows := make([]float64, len(candles))
	ages := make([]float64, len(candles))
	for i, candle := range candles {
		symbols[i], highs[i], lows[i], ages[i] = candle.Symbol, candle.High, candle.Low, candle.age(now).Seconds()
	}

	dbCtx, cancel := context.WithTimeout(ctx, priceStreamStoreBudget)
	defer cancel()
	var databaseNow time.Time
	var crossed bool
	// Як і для окремих запитів ціни, порядок створення алерта й угоди визначає годинник PostgreSQL.
	// Алерт бере першу свічку, яка дійшла до рівня, і її крайню ціну.
	err := a.db.QueryRowContext(dbCtx, `WITH candle AS (
			SELECT symbol, high, low, number, clock_timestamp() - age * INTERVAL '1 second' AS started_at
			FROM unnest($1::text[], $2::float8[], $3::float8[], $4::float8[]) WITH ORDINALITY AS c(symbol, high, low, age, number)
		), captured AS (
			INSERT INTO price_alert_crossings (alert_id, price, observed_at)
			SELECT pa.id, CASE WHEN pa.change_percent > 0 THEN candle.high ELSE candle.low END, clock_timestamp()
			FROM candle JOIN price_alerts AS pa ON pa.symbol = candle.symbol
			WHERE $5 AND pa.status = 'active' AND pa.created_at < candle.started_at AND pa.base_price_at <= candle.started_at
			AND ((pa.change_percent > 0 AND pa.target_price <= candle.high) OR (pa.change_percent < 0 AND pa.target_price >= candle.low))
			ORDER BY candle.number, pa.id
			ON CONFLICT (alert_id) DO NOTHING RETURNING alert_id
		)
		SELECT clock_timestamp(), EXISTS (SELECT 1 FROM captured) OR EXISTS (SELECT 1 FROM price_alert_crossings)`,
		symbols, highs, lows, ages, a.priceAlertsEnabled).Scan(&databaseNow, &crossed)
	if err != nil {
		return false, err
	}
	for _, candle := range candles {
		a.priceCache.StoreAt(candle.Symbol, candle.Close, databaseNow.Add(-time.Since(candle.ReceivedAt)))
		a.streamedAt.Store(candle.Symbol, candle.ReceivedAt)
	}
	return crossed, nil
}

// priceIsStreamed повідомляє, що ціна монети надходить із потоку й запитувати її окремо не потрібно.
func (a *App) priceIsStreamed(symbol string) bool {
	receivedAt, ok := a.streamedAt.Load(symbol)
	return ok && time.Since(receivedAt.(time.Time)) < priceStreamFreshness
}
