package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

const (
	priceFreshnessLimit = time.Minute
	// Початок 24-годинного вікна рухається повільно, тому допускає довшу перерву в оновленнях.
	marketStatsInterval    = time.Minute
	dayOpenFreshnessLimit  = 10 * time.Minute
	historyRefreshInterval = 5 * time.Minute
	historyFreshnessLimit  = 30 * time.Minute
)

func (a *App) startPriceTicker(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	slog.Info("background crypto price ticker service started")
	a.fetchAndCachePrices(ctx)

	for {
		select {
		case <-ticker.C:
			a.fetchAndCachePrices(ctx)
		case <-ctx.Done():
			slog.Info("background price ticker successfully stopped")
			return
		}
	}
}

// Добова зміна, історія для графіків і курс гривні оновлюються окремо: їх затримка або помилка не впливає на ціни та перевірку алертів.
func (a *App) startMarketStatsTicker(ctx context.Context) {
	ticker := time.NewTicker(marketStatsInterval)
	defer ticker.Stop()

	for {
		a.fetchAndCacheDayOpens(ctx)
		if a.priceCardsEnabled {
			a.fetchAndCacheHistory(ctx)
		}
		a.fetchAndCacheUAHRate(ctx)
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (a *App) fetchAndCacheDayOpens(ctx context.Context) {
	var wg sync.WaitGroup
	for _, coin := range trackedCoins {
		wg.Add(1)
		go func(symbol string) {
			defer wg.Done()
			open, err := a.fetchDayOpen(ctx, symbol)
			if err != nil {
				if ctx.Err() == nil {
					appmetrics.BinanceRequestsTotal.WithLabelValues(symbol, "day_open_error").Inc()
					slog.Warn("failed to fetch 24h opening price", "symbol", symbol, "error", err)
				}
				return
			}
			a.priceCache.StoreDayOpen(symbol, open, time.Now().UTC())
		}(coin.Symbol)
	}
	wg.Wait()
}

// fetchAndCacheHistory оновлює графіки раз на historyRefreshInterval, а після помилки пробує вже за хвилину.
func (a *App) fetchAndCacheHistory(ctx context.Context) {
	var wg sync.WaitGroup
	for _, coin := range apptelegram.AlertCoins {
		symbol := coin + "USDT"
		if history := a.priceCache.History(symbol, time.Now().UTC()); len(history.Day) > 0 &&
			time.Since(history.UpdatedAt) < historyRefreshInterval {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			day, dayErr := a.fetchCloses(ctx, symbol, "15m", 96)
			month, monthErr := a.fetchCloses(ctx, symbol, "8h", 90)
			if err := errors.Join(dayErr, monthErr); err != nil {
				if ctx.Err() == nil {
					appmetrics.BinanceRequestsTotal.WithLabelValues(symbol, "history_error").Inc()
					slog.Warn("failed to fetch price history", "symbol", symbol, "error", err)
				}
				return
			}
			a.priceCache.StoreHistory(symbol, PriceHistory{Day: day, Month: month, UpdatedAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
}

// fetchCloses повертає ціни закриття свічок Binance від старих до нових.
func (a *App) fetchCloses(ctx context.Context, symbol, interval string, limit int) ([]float64, error) {
	const closeIndex = 4
	var candles [][]json.RawMessage
	if err := a.getBinanceJSON(ctx, fmt.Sprintf("klines?symbol=%s&interval=%s&limit=%d", symbol, interval, limit), &candles); err != nil {
		return nil, err
	}
	if len(candles) < limit/2 {
		return nil, fmt.Errorf("binance returned %d of %d candles", len(candles), limit)
	}
	closes := make([]float64, len(candles))
	for i, candle := range candles {
		var raw string
		if len(candle) <= closeIndex {
			return nil, errors.New("binance candle has no close price")
		}
		if err := json.Unmarshal(candle[closeIndex], &raw); err != nil {
			return nil, fmt.Errorf("decode candle close price: %w", err)
		}
		price, err := parseMarketPrice(raw)
		if err != nil {
			return nil, fmt.Errorf("parse candle close price: %w", err)
		}
		// Шести значущих цифр досить для графіка, а картка в черзі займає менше місця.
		if closes[i], err = strconv.ParseFloat(strconv.FormatFloat(price, 'g', 6, 64), 64); err != nil {
			return nil, err
		}
	}
	return closes, nil
}

func (a *App) getBinanceJSON(ctx context.Context, endpoint string, target any) error {
	return a.getJSON(ctx, "https://api.binance.com/api/v3/"+endpoint, target)
}

func (a *App) getJSON(ctx context.Context, url string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned status %d", req.URL.Host, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 102400)).Decode(target); err != nil {
		return fmt.Errorf("decode %s response: %w", req.URL.Host, err)
	}
	return nil
}

func (a *App) fetchDayOpen(ctx context.Context, symbol string) (float64, error) {
	var data struct {
		Symbol    string `json:"symbol"`
		OpenPrice string `json:"openPrice"`
	}
	if err := a.getBinanceJSON(ctx, fmt.Sprintf("ticker/24hr?symbol=%s&type=MINI", symbol), &data); err != nil {
		return 0, err
	}
	if data.Symbol != symbol {
		return 0, fmt.Errorf("24h ticker symbol %q does not match request", data.Symbol)
	}
	return parseMarketPrice(data.OpenPrice)
}

// fetchAndCachePrices запитує ціни, яких зараз немає в потоці, а ціни з потоку зберігає в БД для наступного запуску.
func (a *App) fetchAndCachePrices(ctx context.Context) {
	// Уже зафіксовані перетини обробляємо навіть без нових цін або після вимкнення створення alerts.
	defer a.deliverPriceAlertCrossings(ctx)
	var observationStartedAt time.Time
	if a.priceAlertsEnabled {
		var err error
		observationStartedAt, err = a.beginPriceObservation(ctx)
		if err != nil {
			appmetrics.DBOperationsTotal.WithLabelValues("price_observation_start", "error").Inc()
			slog.Error("failed to start price alert observation", "error", err)
			return
		}
	}
	var wg sync.WaitGroup
	for _, coin := range trackedCoins {
		wg.Add(1)
		go func(c struct{ Symbol, Label string }) {
			defer wg.Done()

			if entry, ok := a.priceCache.Load(c.Symbol); ok && a.priceIsStreamed(c.Symbol) {
				if _, err := a.persistObservedMarketPrice(ctx, c.Symbol, entry.Current, time.Time{}); err != nil && ctx.Err() == nil {
					appmetrics.DBOperationsTotal.WithLabelValues("price_upsert", "error").Inc()
					slog.Error("failed to persist streamed price", "symbol", c.Symbol, "error", err)
				}
				return
			}

			url := fmt.Sprintf("https://api.binance.com/api/v3/ticker/price?symbol=%s", c.Symbol)
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "request_create_error").Inc()
				slog.Error("failed to create ticker request", "symbol", c.Symbol, "error", err)
				return
			}

			resp, err := a.httpClient.Do(req)
			if err != nil {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "request_error").Inc()
				slog.Error("binance standard fetch failed", "symbol", c.Symbol, "error", err)
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "bad_status").Inc()
				slog.Error(
					"binance gateway returned non-200 status code",
					"symbol",
					c.Symbol,
					"status",
					resp.StatusCode,
				)
				return
			}

			var data struct {
				Symbol string `json:"symbol"`
				Price  string `json:"price"`
			}
			limitedBody := io.LimitReader(resp.Body, 102400)
			if err := json.NewDecoder(limitedBody).Decode(&data); err != nil {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "decode_error").Inc()
				slog.Error(
					"failed to decode binance ticker payload",
					"symbol",
					c.Symbol,
					"error",
					err,
				)
				return
			}
			if data.Symbol != c.Symbol {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "symbol_mismatch").Inc()
				slog.Error(
					"binance ticker symbol does not match request",
					"expected_symbol",
					c.Symbol,
					"received_symbol",
					data.Symbol,
				)
				return
			}

			price, err := parseMarketPrice(data.Price)
			if err != nil {
				appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "parse_error").Inc()
				slog.Error(
					"failed to parse standard float rate value",
					"symbol",
					c.Symbol,
					"error",
					err,
				)
				return
			}

			storedAt, err := a.persistObservedMarketPrice(ctx, c.Symbol, price, observationStartedAt)
			if err != nil {
				appmetrics.DBOperationsTotal.WithLabelValues("price_upsert", "error").Inc()
				slog.Error(
					"failed to persist fetched price",
					"symbol",
					c.Symbol,
					"error",
					err,
				)
				return
			}

			appmetrics.DBOperationsTotal.WithLabelValues("price_upsert", "success").Inc()
			appmetrics.BinanceRequestsTotal.WithLabelValues(c.Symbol, "success").Inc()
			a.priceCache.StoreAt(c.Symbol, price, storedAt)
		}(coin)
	}
	wg.Wait()
	a.observePriceAges(time.Now().UTC())
}

func (a *App) deliverPriceAlertCrossings(ctx context.Context) {
	triggered, err := a.processPriceAlertCrossings(ctx)
	if err != nil && ctx.Err() == nil {
		appmetrics.DBOperationsTotal.WithLabelValues("evaluate_price_alerts", "error").Inc()
		slog.Error("failed to process price alert crossings", "error", err)
	}
	if triggered > 0 {
		notify(a.alertSignal)
	}
}

// Межу спостереження беремо з БД до HTTP-запитів, а не після затриманого запису ціни.
func (a *App) beginPriceObservation(ctx context.Context) (time.Time, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var startedAt time.Time
	if err := a.db.QueryRowContext(dbCtx, `SELECT clock_timestamp()`).Scan(&startedAt); err != nil {
		return time.Time{}, err
	}
	return startedAt, nil
}

func (a *App) persistObservedMarketPrice(ctx context.Context, symbol string, price float64, startedAt time.Time) (time.Time, error) {
	if !isValidMarketPrice(price) {
		return time.Time{}, errors.New("cannot persist invalid market price")
	}
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(dbCtx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var storedAt time.Time
	err = tx.QueryRowContext(dbCtx,
		`INSERT INTO market_prices (symbol, price, updated_at) VALUES ($1, $2, clock_timestamp())
		 ON CONFLICT (symbol) DO UPDATE SET price = EXCLUDED.price, updated_at = clock_timestamp()
		 RETURNING updated_at`, symbol, price).Scan(&storedAt)
	if err != nil {
		return time.Time{}, err
	}
	if a.priceAlertsEnabled && !startedAt.IsZero() {
		// Ціна та обов'язок обробити її перетини фіксуються одним commit.
		if err := capturePriceAlertCrossings(dbCtx, tx, symbol, price, priceObservation{StartedAt: startedAt, StoredAt: storedAt}); err != nil {
			return time.Time{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, err
	}
	return storedAt, nil
}

func parseMarketPrice(raw string) (float64, error) {
	price, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, err
	}
	if !isValidMarketPrice(price) {
		return 0, fmt.Errorf("price must be finite and greater than zero")
	}
	return price, nil
}

func isValidMarketPrice(price float64) bool {
	return !math.IsNaN(price) && !math.IsInf(price, 0) && price > 0
}

func (a *App) getFormattedPricesFromCache(lang string) string {
	return a.getFormattedPricesFromCacheAt(lang, time.Now().UTC())
}

func (a *App) getFormattedPricesFromCacheAt(lang string, now time.Time) string {
	results := make([]string, len(trackedCoins))
	var oldestUpdate time.Time
	hasData := false
	hasStaleData := false
	hasAnyChange := false

	for idx, coin := range trackedCoins {
		entry, ok := a.priceCache.Load(coin.Symbol)
		if !ok {
			results[idx] = fmt.Sprintf("⚪️ %s: %s", coin.Label, apptelegram.Text(lang, "no_data"))
			continue
		}

		hasData = true
		if !entry.UpdatedAt.IsZero() && (oldestUpdate.IsZero() || entry.UpdatedAt.Before(oldestUpdate)) {
			oldestUpdate = entry.UpdatedAt
		}

		age := priceAge(now, entry.UpdatedAt)
		stale := entry.UpdatedAt.IsZero() || age > priceFreshnessLimit
		change, hasChange := a.priceCache.DayChange(coin.Symbol, now)
		if stale {
			hasStaleData = true
			hasChange = false
		}
		hasAnyChange = hasAnyChange || hasChange
		results[idx] = a.formatPriceLine(lang, coin.Label, entry.Current, change, hasChange, stale, now)
	}

	if rate, ok := a.uahRate(now); ok {
		results = append(results, fmt.Sprintf("💵 %s *%s* · %s",
			uahRateLabel, apptelegram.FormatUAH(lang, rate), apptelegram.Text(lang, "nbu_rate")))
	}
	if hasData && !oldestUpdate.IsZero() {
		results = append(
			results,
			"",
			fmt.Sprintf(
				apptelegram.Text(lang, "price_data_time"),
				oldestUpdate.In(a.kyivLoc).Format("15:04:05"),
			),
		)
	}
	if hasStaleData {
		results = append(results, apptelegram.Text(lang, "stale_data"))
	}
	if hasAnyChange {
		results = append(results, "_"+apptelegram.Text(lang, "dynamics")+"_")
	}

	a.observePriceAges(now)
	return strings.Join(results, "\n")
}

func (a *App) formatPriceLine(
	lang, label string,
	price, change float64,
	hasChange, stale bool,
	now time.Time,
) string {
	emoji := "⚪️"
	switch {
	case stale:
		emoji = "⚠️"
	case hasChange && change >= 0.005:
		emoji = "🟢"
	case hasChange && change <= -0.005:
		emoji = "🔴"
	}

	parts := []string{fmt.Sprintf("%s %s *%s*", emoji, label, apptelegram.FormatUSD(lang, price))}
	if rate, ok := a.uahRate(now); ok {
		parts = append(parts, apptelegram.FormatUAH(lang, price*rate))
	}
	if hasChange {
		parts = append(parts, apptelegram.FormatChange(change))
	}
	return strings.Join(parts, " · ")
}

func priceAge(now, updatedAt time.Time) time.Duration {
	if updatedAt.IsZero() {
		return 0
	}

	age := now.Sub(updatedAt)
	if age < 0 {
		return 0
	}
	return age
}

func (a *App) observePriceAges(now time.Time) {
	for _, coin := range trackedCoins {
		entry, ok := a.priceCache.Load(coin.Symbol)
		if !ok || entry.UpdatedAt.IsZero() {
			continue
		}
		appmetrics.PriceAgeSeconds.WithLabelValues(coin.Symbol).Set(priceAge(now, entry.UpdatedAt).Seconds())
	}
}

func (a *App) getLangWithDB(ctx context.Context, db databaseExecutor, chatID int64) string {
	var lang string
	err := db.QueryRowContext(ctx, "SELECT language_code FROM subscribers WHERE chat_id = $1", chatID).
		Scan(&lang)
	if err != nil {
		return "ua"
	}

	if !apptelegram.AllowedLanguage(lang) {
		return "ua"
	}
	return lang
}

func (a *App) isSubscribed(ctx context.Context, chatID int64) (bool, error) {
	return a.isSubscribedWithDB(ctx, a.db, chatID)
}

func (a *App) isSubscribedWithDB(
	ctx context.Context,
	db databaseExecutor,
	chatID int64,
) (bool, error) {
	var subscribed bool
	err := db.QueryRowContext(ctx, "SELECT is_subscribed FROM subscribers WHERE chat_id = $1", chatID).
		Scan(&subscribed)
	if errors.Is(err, sql.ErrNoRows) {
		appmetrics.DBOperationsTotal.WithLabelValues("check_subscription", "not_found").Inc()
		return false, nil
	}
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("check_subscription", "error").Inc()
		return false, err
	}

	if subscribed {
		appmetrics.DBOperationsTotal.WithLabelValues("check_subscription", "active").Inc()
	} else {
		appmetrics.DBOperationsTotal.WithLabelValues("check_subscription", "inactive").Inc()
	}

	return subscribed, nil
}

// --- ПРОГРІВ КЕШУ З БД ---

func (a *App) WarmupCache(ctx context.Context) {
	pricesCtx, pricesCancel := context.WithTimeout(ctx, 5*time.Second)
	defer pricesCancel()

	rows, err := a.db.QueryContext(pricesCtx, "SELECT symbol, price, updated_at FROM market_prices")
	if err != nil {
		slog.Error("failed to load price cache from database", "error", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var s string
		var p float64
		var updatedAt time.Time
		if err := rows.Scan(&s, &p, &updatedAt); err != nil {
			slog.Error("failed to scan price cache row", "error", err)
			continue
		}
		if !isValidMarketPrice(p) {
			slog.Warn("skipped invalid persisted market price", "symbol", s)
			continue
		}
		a.priceCache.StoreAt(s, p, updatedAt)
	}

	if err := rows.Err(); err != nil {
		slog.Error("failed while iterating price cache rows", "error", err)
	}
	a.observePriceAges(time.Now().UTC())

	slog.Info(
		"price cache warmup completed",
		"prices",
		len(trackedCoins),
	)
}

// --- ДОВГОТРИВАЛИЙ ПУЛ ВОРКЕРІВ ДЛЯ CRON І TELEGRAM-ОНОВЛЕНЬ ---
