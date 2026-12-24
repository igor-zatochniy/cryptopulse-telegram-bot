package app

import (
	"encoding/json"
	"errors"
	"net"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

// notificationAttemptsExhausted вирішує, чи припинити доставку після тимчасової помилки.
// Планове сповіщення замінить наступний cron, а ціновий алерт одноразовий, тому його повторюємо до кінця вікна.
func notificationAttemptsExhausted(job NotificationJob, now time.Time, deliveryErr error) bool {
	if job.Attempts < workers.NotificationJobMaxAttempts {
		return false
	}
	if job.Kind != notificationPriceAlert {
		return true
	}
	// Telegram уже прийняв повідомлення, але результат не розібрано: нові спроби лише дублюватимуть його.
	var resultErr *json.UnmarshalTypeError
	if errors.As(deliveryErr, &resultErr) {
		return true
	}
	return priceAge(now, job.ScheduledAt) >= workers.PriceAlertDeliveryWindow
}

func notificationSendRetryDelay(job NotificationJob, sendErr error) time.Duration {
	if job.Kind == notificationPriceAlert && telegramDeliveryUncertain(sendErr) {
		return workers.UncertainDeliveryRetryDelay(job.Attempts)
	}
	return telegramRetryDelay(job.Attempts, sendErr)
}

// telegramDeliveryUncertain відрізняє явну відмову API чи невстановлене з'єднання від втраченої відповіді.
func telegramDeliveryUncertain(sendErr error) bool {
	var telegramErr *tgbotapi.Error
	if errors.As(sendErr, &telegramErr) {
		return false
	}
	var networkErr *net.OpError
	return !errors.As(sendErr, &networkErr) || networkErr.Op != "dial"
}
