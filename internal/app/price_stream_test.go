package app

import (
	"fmt"
	"testing"
	"time"
)

// candleMessage повторює справжнє повідомлення Binance з усіма полями: частина ключів відрізняється лише регістром.
func candleMessage(symbol string, startedAt, sentAt int64, high, low, last string) string {
	return fmt.Sprintf(`{"stream":"x@kline_1s","data":{"e":"kline","E":%d,"s":%q,"k":{"t":%d,"T":%d,"s":%q,"i":"1s",
		"f":100,"L":200,"o":"%s","c":%q,"h":%q,"l":%q,"v":"1000","n":3,"x":true,"q":"1.0000","V":"500","Q":"0.500","B":"0"}}}`,
		sentAt, symbol, startedAt, startedAt+999, symbol, low, last, high, low)
}

func TestParsePriceCandle(t *testing.T) {
	const start = int64(1798403448000)
	now := time.Now()
	candle, ok, err := parsePriceCandle([]byte(candleMessage("BTCUSDT", start, start+1064, "50310.5", "50299.98", "50300.1")), now)
	want := priceCandle{Symbol: "BTCUSDT", High: 50310.5, Low: 50299.98, Close: 50300.1, Span: 1064 * time.Millisecond, ReceivedAt: now}
	if err != nil || !ok || candle != want {
		t.Fatalf("candle = %+v, %v, %v; want %+v", candle, ok, err, want)
	}

	for _, service := range []string{`{"result":null,"id":1}`, `{"stream":"","data":{"e":"serverShutdown","E":1770123456789}}`} {
		if _, ok, err := parsePriceCandle([]byte(service), now); ok || err != nil {
			t.Fatalf("service message %s: %v, %v", service, ok, err)
		}
	}

	for name, message := range map[string]string{
		"not JSON":            `price`,
		"unknown symbol":      candleMessage("DOGEUSDT", start, start+1000, "2", "1", "1"),
		"zero price":          candleMessage("BTCUSDT", start, start+1000, "2", "0", "1"),
		"not a number":        candleMessage("BTCUSDT", start, start+1000, "NaN", "1", "1"),
		"low above high":      candleMessage("BTCUSDT", start, start+1000, "1", "2", "2"),
		"close outside range": candleMessage("BTCUSDT", start, start+1000, "2", "1", "3"),
		"sent before start":   candleMessage("BTCUSDT", start, start-1, "2", "1", "1"),
		"sent too late":       candleMessage("BTCUSDT", start, start+61000, "2", "1", "1"),
	} {
		if _, ok, err := parsePriceCandle([]byte(message), now); ok || err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

func TestPriceStreamURLFollowsTrackedCoins(t *testing.T) {
	want := "wss://example.test/stream?streams=btcusdt@kline_1s/ethusdt@kline_1s/solusdt@kline_1s/bnbusdt@kline_1s"
	if got := priceStreamURL("wss://example.test"); got != want {
		t.Fatalf("url = %s, want %s", got, want)
	}
}

func TestPriceStreamDelayGrowsToLimit(t *testing.T) {
	for failures, want := range map[int]time.Duration{0: time.Second, 1: time.Second, 2: 2 * time.Second, 4: 8 * time.Second, 6: 30 * time.Second, 1000: 30 * time.Second} {
		if got := priceStreamDelay(failures); got != want {
			t.Errorf("delay after %d failures = %v, want %v", failures, got, want)
		}
	}
}

func TestFreshCandlesDropsOldOnes(t *testing.T) {
	now := time.Now()
	candles := []priceCandle{
		{Symbol: "old", Span: time.Second, ReceivedAt: now.Add(-59 * time.Second)},
		{Symbol: "fresh", Span: time.Second, ReceivedAt: now.Add(-57 * time.Second)},
	}
	if fresh := freshCandles(candles, now); len(fresh) != 1 || fresh[0].Symbol != "fresh" {
		t.Fatalf("fresh candles = %+v", fresh)
	}
}
