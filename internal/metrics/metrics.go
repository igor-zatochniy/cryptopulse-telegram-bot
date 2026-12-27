// Package metrics містить Prometheus-метрики застосунку.
package metrics

import (
	"database/sql"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	CronRunsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_cron_runs_total",
			Help: "Total number of cron endpoint executions by result status.",
		},
		[]string{"status"},
	)
	CronClaimedSubscribersTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "cryptopulse_cron_claimed_subscribers_total",
			Help: "Total number of subscribers claimed by cron batches.",
		},
	)
	CronDeliveriesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_cron_deliveries_total",
			Help: "Total number of scheduled Telegram delivery attempts by result status.",
		},
		[]string{"status"},
	)
	PriceAlertDeliveriesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_price_alert_deliveries_total",
			Help: "Total number of one-shot price alert delivery attempts by result status.",
		},
		[]string{"status"},
	)
	WebhookUpdatesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_webhook_updates_total",
			Help: "Total number of Telegram webhook updates by result status.",
		},
		[]string{"status"},
	)
	TelegramSendErrorsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_telegram_send_errors_total",
			Help: "Total number of Telegram send/edit errors by type.",
		},
		[]string{"type"},
	)
	TelegramRepliesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_telegram_replies_total",
			Help: "Total number of durable interactive Telegram replies by result status.",
		},
		[]string{"status"},
	)
	BinanceRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_binance_requests_total",
			Help: "Total number of Binance ticker requests by symbol and result status.",
		},
		[]string{"symbol", "status"},
	)
	PriceStreamConnectionsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_price_stream_connections_total",
			Help: "Total number of Binance price stream connections by status: opened, closed or failed.",
		},
		[]string{"status"},
	)
	NBURequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_nbu_requests_total",
			Help: "Total number of National Bank of Ukraine rate requests by result status.",
		},
		[]string{"status"},
	)
	PriceAgeSeconds = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "cryptopulse_price_age_seconds",
			Help: "Age in seconds of the latest successfully fetched price by symbol.",
		},
		[]string{"symbol"},
	)
	DBOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "cryptopulse_db_operations_total",
			Help: "Total number of database operations by operation name and result status.",
		},
		[]string{"operation", "status"},
	)
	DBPoolConnections = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "cryptopulse_db_pool_connections",
			Help: "Current PostgreSQL connection count by pool and state.",
		},
		[]string{"pool", "state"},
	)
	DBPoolWaitCount = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "cryptopulse_db_pool_wait_count",
			Help: "Cumulative number of waits for a PostgreSQL connection by pool.",
		},
		[]string{"pool"},
	)
	DBPoolWaitDurationSeconds = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "cryptopulse_db_pool_wait_duration_seconds",
			Help: "Cumulative time spent waiting for PostgreSQL connections by pool.",
		},
		[]string{"pool"},
	)
)

// ObserveDBPool оновлює metrics без окремої polling goroutine безпосередньо перед scrape.
func ObserveDBPool(poolName string, db *sql.DB) {
	if db == nil {
		return
	}

	stats := db.Stats()
	DBPoolConnections.WithLabelValues(poolName, "open").Set(float64(stats.OpenConnections))
	DBPoolConnections.WithLabelValues(poolName, "in_use").Set(float64(stats.InUse))
	DBPoolConnections.WithLabelValues(poolName, "idle").Set(float64(stats.Idle))
	DBPoolConnections.WithLabelValues(poolName, "max_open").Set(float64(stats.MaxOpenConnections))
	DBPoolWaitCount.WithLabelValues(poolName).Set(float64(stats.WaitCount))
	DBPoolWaitDurationSeconds.WithLabelValues(poolName).Set(stats.WaitDuration.Seconds())
}
