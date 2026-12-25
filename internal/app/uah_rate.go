package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	appmetrics "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/metrics"
)

const (
	// Офіційний курс долара НБУ: пари USDT/UAH на Binance більше немає.
	uahRateSymbol          = "USDUAH"
	uahRateLabel           = "USD"
	uahRateRefreshInterval = 15 * time.Minute
	// Курс діє цілу добу, тому тимчасова недоступність сайту НБУ не прибирає гривню.
	uahRateFreshnessLimit = 24 * time.Hour
)

// uahRate повертає курс долара до гривні, якщо він достатньо свіжий для перерахунку цін.
func (a *App) uahRate(now time.Time) (float64, bool) {
	entry, ok := a.priceCache.Load(uahRateSymbol)
	if !ok || entry.UpdatedAt.IsZero() || priceAge(now, entry.UpdatedAt) > uahRateFreshnessLimit {
		return 0, false
	}
	return entry.Current, true
}

// uahRateIsCurrent каже, чи можна ще не звертатися до НБУ. О півночі за Києвом починає діяти новий курс.
func (a *App) uahRateIsCurrent(now time.Time) bool {
	entry, ok := a.priceCache.Load(uahRateSymbol)
	return ok && !entry.UpdatedAt.IsZero() && priceAge(now, entry.UpdatedAt) < uahRateRefreshInterval &&
		entry.UpdatedAt.In(a.kyivLoc).Format(time.DateOnly) == now.In(a.kyivLoc).Format(time.DateOnly)
}

func (a *App) fetchAndCacheUAHRate(ctx context.Context) {
	now := time.Now().UTC()
	if a.uahRateIsCurrent(now) {
		return
	}
	rate, err := a.fetchNBURate(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			appmetrics.NBURequestsTotal.WithLabelValues("error").Inc()
			slog.Warn("failed to fetch NBU hryvnia rate", "error", err)
		}
		return
	}
	appmetrics.NBURequestsTotal.WithLabelValues("success").Inc()

	// Курс у БД потрібен лише після перезапуску, тому помилка запису не заважає показати його зараз.
	storedAt, err := a.persistObservedMarketPrice(ctx, uahRateSymbol, rate, time.Time{})
	if err != nil {
		appmetrics.DBOperationsTotal.WithLabelValues("price_upsert", "error").Inc()
		slog.Error("failed to persist NBU hryvnia rate", "error", err)
		storedAt = now
	}
	a.priceCache.StoreAt(uahRateSymbol, rate, storedAt)
}

// fetchNBURate запитує курс на конкретну дату: без неї НБУ вдень уже віддає курс наступного робочого дня.
func (a *App) fetchNBURate(ctx context.Context, at time.Time) (float64, error) {
	day := at.In(a.kyivLoc)
	var rates []struct {
		Currency string  `json:"cc"`
		Date     string  `json:"exchangedate"`
		Rate     float64 `json:"rate"`
	}
	url := "https://bank.gov.ua/NBUStatService/v1/statdirectory/exchange?json&valcode=USD&date=" + day.Format("20060102")
	if err := a.getJSON(ctx, url, &rates); err != nil {
		return 0, err
	}
	if len(rates) != 1 {
		return 0, fmt.Errorf("NBU returned %d rates instead of one", len(rates))
	}
	if rates[0].Currency != "USD" || rates[0].Date != day.Format("02.01.2006") {
		return 0, fmt.Errorf("NBU returned %q for %q", rates[0].Currency, rates[0].Date)
	}
	if !isValidMarketPrice(rates[0].Rate) {
		return 0, fmt.Errorf("NBU returned invalid rate %v", rates[0].Rate)
	}
	return rates[0].Rate, nil
}
