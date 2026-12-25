//go:build integration

package app

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestIntegrationNBURateSurvivesRestartAndOutage(t *testing.T) {
	db := setupIntegrationDB(t)
	a := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	requests := 0
	a.httpClient = &http.Client{Transport: quoteTransport(func(*http.Request) string {
		requests++
		return fmt.Sprintf(`[{"rate":44.9557,"cc":"USD","exchangedate":%q}]`, time.Now().In(a.kyivLoc).Format("02.01.2006"))
	})}
	a.fetchAndCacheUAHRate(context.Background())
	a.fetchAndCacheUAHRate(context.Background())
	if rate, ok := a.uahRate(time.Now()); !ok || rate != 44.9557 {
		t.Fatalf("rate = %v, %v", rate, ok)
	}
	if requests != 1 {
		t.Errorf("fresh rate was requested %d times", requests)
	}

	// Після перезапуску НБУ недоступний, а збережений курс ще чинний.
	restarted := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	restarted.httpClient = &http.Client{Transport: quoteTransport(func(*http.Request) string { return `[]` })}
	requireSQL(t, db, `UPDATE market_prices SET updated_at = NOW() - INTERVAL '1 hour' WHERE symbol = 'USDUAH'`)
	restarted.WarmupCache(context.Background())
	restarted.fetchAndCacheUAHRate(context.Background())
	if rate, ok := restarted.uahRate(time.Now()); !ok || rate != 44.9557 {
		t.Errorf("rate after restart = %v, %v", rate, ok)
	}
}
