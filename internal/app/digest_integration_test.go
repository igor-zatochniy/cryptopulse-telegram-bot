//go:build integration

package app

import (
	"context"
	"database/sql"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// newDigestApp підбирає часовий пояс, у якому зараз полудень: тести не залежать від часу запуску.
func newDigestApp(t *testing.T) (*App, *sql.DB, *photoTelegram) {
	t.Helper()
	a, db, telegram := newCardApp(t)
	now := time.Now().UTC()
	a.kyivLoc = time.FixedZone("noon", 12*3600-(now.Hour()*3600+now.Minute()*60))
	return a, db, telegram
}

func insertDigestForTest(t *testing.T, db *sql.DB, chatID int64, minute int, lastSentAgo string) {
	t.Helper()
	requireSQL(t, db, `INSERT INTO subscribers (chat_id, interval_minutes, last_sent, language_code, is_subscribed, digest_minute)
		VALUES ($1, 1440, NOW() - $2::interval, 'ua', TRUE, $3)`, chatID, lastSentAgo, minute)
}

func createdForTest(t *testing.T, a *App) int {
	t.Helper()
	created, err := a.createDueNotificationJobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestIntegrationDigestIsDueOnceADayAtItsTime(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	noon := a.kyivMinute(time.Now())
	insertDigestForTest(t, db, 1, noon, "1 day")        // саме час
	insertDigestForTest(t, db, 2, noon-120, "20 hour")  // сервіс спав дві години
	insertDigestForTest(t, db, 3, noon-240, "1 day")    // уже пізно, чекаємо завтра
	insertDigestForTest(t, db, 4, noon+30, "2 day")     // ще рано
	insertDigestForTest(t, db, 5, noon-60, "30 minute") // час вибрано вже після цієї години
	insertSubscriber(t, db, 6, true, 60, "ua", time.Now().Add(-30*time.Minute))
	if n := createdForTest(t, a); n != 2 {
		t.Fatalf("created %d jobs, want 2", n)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM notification_jobs WHERE digest AND card IS NOT NULL AND kind = 'scheduled' AND chat_id IN (1, 2)`)

	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if len(calls) != 2 {
		t.Fatalf("delivered %+v", calls)
	}
	for _, call := range calls {
		if call.method != "sendPhoto" || !call.silent || call.photoBytes < 10000 || !strings.Contains(call.markup, "digest_off") {
			t.Errorf("digest: %+v", call)
		}
	}
	if n := createdForTest(t, a); n != 0 {
		t.Fatalf("digest repeated: %d", n)
	}
	// Наступного дня зведення приходить знову.
	requireSQL(t, db, `UPDATE subscribers SET last_sent = last_sent - INTERVAL '1 day' WHERE chat_id = 1`)
	if n := createdForTest(t, a); n != 1 {
		t.Fatalf("next day created %d", n)
	}
}

func TestIntegrationLateDigestCrossesMidnight(t *testing.T) {
	a, db, _ := newDigestApp(t)
	now := time.Now().UTC()
	a.kyivLoc = time.FixedZone("after midnight", 1800-(now.Hour()*3600+now.Minute()*60)) // зараз 00:30
	insertDigestForTest(t, db, 1, 22*60, "1 day")                                        // сервіс спав з 22:00
	insertDigestForTest(t, db, 2, 0, "1 day")                                            // опівнічне зведення
	insertDigestForTest(t, db, 3, 22*60, "150 minute")                                   // вчорашнє вже надіслано
	insertDigestForTest(t, db, 4, 20*60+30, "1 day")                                     // запізно
	insertDigestForTest(t, db, 5, 60, "1 day")                                           // ще рано
	insertDigestForTest(t, db, 6, 23*60+45, "10 minute")                                 // час вибрано вже після нього
	if n := createdForTest(t, a); n != 2 {
		t.Fatalf("created %d jobs, want 2", n)
	}
	assertSQLCount(t, db, 2, `SELECT COUNT(*) FROM notification_jobs WHERE chat_id IN (1, 2)`)
}

// clockSetBackZone — пояс, де зараз полудень, а пів години тому годинник перевели на годину назад.
func clockSetBackZone(t *testing.T, now time.Time) *time.Location {
	t.Helper()
	offset := 12*3600 - (now.Hour()*3600 + now.Minute()*60)
	data := append([]byte("TZif"), make([]byte, 16)...)
	for _, count := range []int{0, 0, 0, 1, 2, 8} {
		data = binary.BigEndian.AppendUint32(data, uint32(count))
	}
	data = binary.BigEndian.AppendUint32(data, uint32(now.Add(-30*time.Minute).Unix()))
	data = append(data, 1)
	data = append(binary.BigEndian.AppendUint32(data, uint32(int32(offset+3600))), 1, 0)
	data = append(binary.BigEndian.AppendUint32(data, uint32(int32(offset))), 0, 4)
	location, err := time.LoadLocationFromTZData("clock set back", append(data, "OLD\x00NEW\x00"...))
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func TestIntegrationDigestComesOnceWhenTheHourRepeats(t *testing.T) {
	a, db, _ := newDigestApp(t)
	a.kyivLoc = clockSetBackZone(t, time.Now().UTC())
	// 11:45 було 75 хвилин тому й ще раз 15 хвилин тому.
	repeated := a.kyivMinute(time.Now()) - 15
	insertDigestForTest(t, db, 1, repeated, "75 minute")
	insertDigestForTest(t, db, 2, repeated, "1 day")
	if n := createdForTest(t, a); n != 1 {
		t.Fatalf("created %d jobs, want 1", n)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE chat_id = 2`)
}

func TestIntegrationTimeCommandSetsTheExactMinute(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	send := func(id int, text, want, markup string, minute int) {
		t.Helper()
		update := commandUpdateWithID(id, 5, text)
		update.Message.Entities[0].Length = len(strings.Fields(text)[0])
		processOrderedUpdateForTest(t, a, update)
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 || !strings.HasPrefix(calls[0].text, want) || !strings.Contains(calls[0].markup, markup) {
			t.Fatalf("%s: %+v", text, calls)
		}
		assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND digest_minute = $1`, minute)
	}
	send(1, "/subscribe", "*Зведення щодня о 09:00*", "digest_hours", 540)
	send(2, "/time 07:30", "*Зведення щодня о 07:30*", "digest_hours", 450)
	send(3, "/time 25:00", "*Не зрозумів час*", "digest_at_1380", 450)
	send(4, "/time", "*Зведення щодня о 07:30*", "digest_hours", 450)
	send(5, "/interval 24.00", "*Зведення щодня о 00:00*", `"• 00:00"`, 0)
	tapPhotoForTest(t, a, 6, 5, "digest_hours")
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || !strings.HasPrefix(calls[0].text, "*Обери годину*") || !strings.Contains(calls[0].markup, `"• 00"`) {
		t.Fatalf("hours: %+v", calls)
	}
	send(7, "/unsubscribe", "*Розсилку вимкнено*", "digest_on", 0)
	// Вимкнену розсилку написаний час вмикає; незрозумілий час підказує, як це зробити.
	send(8, "/time", "*Розсилку вимкнено*", "digest_on", 0)
	send(9, "/time 25:00", "*Не зрозумів час*\nЗведення зараз вимкнено.", "digest_on", 0)
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM subscribers WHERE is_subscribed`)
	send(10, "/time 10", "*Зведення щодня о 10:00*", "digest_hours", 600)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE is_subscribed`)
}

func TestIntegrationDigestWaitsForFreshPrices(t *testing.T) {
	a, db, _ := newDigestApp(t)
	insertDigestForTest(t, db, 1, a.kyivMinute(time.Now()), "1 day")
	insertSubscriber(t, db, 2, true, 60, "ua", time.Now().Add(-2*time.Hour))
	entry, _ := a.priceCache.Load("SOLUSDT")
	a.priceCache.StoreAt("SOLUSDT", entry.Current, entry.UpdatedAt.Add(-2*time.Minute))
	if n := createdForTest(t, a); n != 1 {
		t.Fatalf("created %d jobs with stale prices, want only the interval one", n)
	}
	a.priceCache.StoreAt("SOLUSDT", entry.Current, entry.UpdatedAt)
	if n := createdForTest(t, a); n != 1 {
		t.Fatalf("created %d jobs with fresh prices", n)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE NOT digest AND card IS NULL AND chat_id = 2`)
}

func TestIntegrationDigestTellsAboutOwnAlertsOnly(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	noon := a.kyivMinute(time.Now())
	insertDigestForTest(t, db, 1, noon, "1 day")
	insertDigestForTest(t, db, 2, noon, "1 day")
	tapButtonForTest(t, a, 1, 1, "alerts_set_BTC_65388_59160")
	tapButtonForTest(t, a, 2, 1, "alerts_set_BTC_68501_56047")
	tapButtonForTest(t, a, 3, 1, "alerts_set_ETH_120_80")
	deliverAllRepliesForTest(t, a)
	if n, err := evaluatePriceAlertQuoteForTest(a, "BTCUSDT", 65412); n != 1 || err != nil {
		t.Fatalf("trigger: %d, %v", n, err)
	}
	setPriceForTest(t, a, "BTCUSDT", 65412)
	deliverAllNotificationsForTest(t, a)
	telegram.take()

	if n := createdForTest(t, a); n != 2 {
		t.Fatalf("created %d", n)
	}
	var own, other string
	if err := db.QueryRow(`SELECT (SELECT message_text FROM notification_jobs WHERE digest AND chat_id = 1),
		(SELECT message_text FROM notification_jobs WHERE digest AND chat_id = 2)`).Scan(&own, &other); err != nil {
		t.Fatal(err)
	}
	own, other = plainSpaces(own), plainSpaces(other)
	if !strings.Contains(own, "BTC дійшов до твого рівня $65 388") || !strings.Contains(own, "Найближчий рівень: BTC ▲ $68 501, ще 4.7%.") {
		t.Errorf("own digest:\n%s", own)
	}
	if strings.Contains(other, "дійшов") || !strings.Contains(other, "Активних алертів немає") {
		t.Errorf("other chat:\n%s", other)
	}

	// Про той самий алерт наступне зведення вже не нагадує.
	deliverAllNotificationsForTest(t, a)
	requireSQL(t, db, `UPDATE price_alerts SET triggered_at = triggered_at - INTERVAL '1 day' WHERE status = 'triggered'`)
	requireSQL(t, db, `UPDATE subscribers SET last_sent = last_sent - INTERVAL '1 day' WHERE chat_id = 1`)
	createdForTest(t, a)
	assertSQLCount(t, db, 0, `SELECT COUNT(*) FROM notification_jobs WHERE digest AND chat_id = 1 AND status = 'pending' AND message_text LIKE '%дійшов%'`)
}

func TestIntegrationSubscriptionStartsWithDailyDigest(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	processOrderedUpdateForTest(t, a, commandUpdateWithID(1, 5, "/subscribe"))
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE is_subscribed AND digest_minute = 540 AND interval_minutes = 1440`)
	deliverAllRepliesForTest(t, a)
	calls := telegram.take()
	if len(calls) != 1 || calls[0].method != "sendPhoto" || !strings.HasPrefix(calls[0].text, "*Зведення щодня о 09:00*") ||
		!strings.Contains(calls[0].markup, `"• 09:00"`) || calls[0].photoBytes < 10000 {
		t.Fatalf("subscribe: %+v", calls)
	}
	if n := createdForTest(t, a); n != 0 {
		t.Fatalf("digest came right after subscribing: %d", n)
	}

	step := func(id int, data, text, markup, state string) {
		t.Helper()
		tapPhotoForTest(t, a, id, 5, data)
		deliverAllRepliesForTest(t, a)
		calls := telegram.take()
		if len(calls) != 1 || calls[0].method != "editMessageCaption" || !strings.HasPrefix(calls[0].text, text) || !strings.Contains(calls[0].markup, markup) {
			t.Fatalf("%s: %+v", data, calls)
		}
		assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND `+state)
	}
	step(2, "digest_at_480", "*Зведення щодня о 08:00*", "• 08:00", "digest_minute = 480 AND interval_minutes = 1440")
	step(3, "digest_often", "*Обери частоту повідомлень*", "digest_menu", "digest_minute = 480")
	step(4, "int_360", "Готово. Надсилатиму курс кожні 6 год.", "digest_menu", "digest_minute IS NULL AND interval_minutes = 360")
	step(5, "digest_menu", "*Курс кожні 6 год*", "digest_at_540", "interval_minutes = 360")
	step(6, "digest_at_1080", "*Зведення щодня о 18:00*", "• 18:00", "digest_minute = 1080")
	step(7, "digest_off", "*Розсилку вимкнено*", "digest_on", "NOT is_subscribed AND digest_minute = 1080")
	step(8, "digest_at_540", "*Розсилку вимкнено*", "digest_on", "NOT is_subscribed AND digest_minute = 1080")
	step(9, "digest_on", "*Зведення щодня о 18:00*", "• 18:00", "is_subscribed AND digest_minute = 1080")
	tapPhotoForTest(t, a, 10, 5, "digest_at_1440")
	assertTelegramReplyCount(t, db, 10, 0)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE digest_minute = 1080`)
}

func TestIntegrationFirstAlertOffersMorningPrices(t *testing.T) {
	a, db, _ := newDigestApp(t)
	const offer, question = "digest_accept", "Надсилати ціни щоранку о 9:00, без звуку?"
	reply := func(id int, chatID int64, data string) storedReply {
		t.Helper()
		tapButtonForTest(t, a, id, chatID, data)
		return onlyReplyForTest(t, db, id)
	}

	// Обидва рівні одним натисканням: єдине запитання — про ціни щоранку.
	if got := reply(1, 5, "alerts_both_BTC_65388_59160"); !strings.HasSuffix(got.text, question) || !strings.Contains(got.markup, offer) {
		t.Fatalf("both levels: %+v", got)
	}
	want := "*Зведення щодня о 09:00*\nБез звуку, за київським часом. " + apptelegram.DigestText("ua", a.nextDigest(540, time.Now()))
	if got := reply(2, 5, offer); got.text != want || !strings.Contains(got.markup, "alerts_list") || !strings.Contains(got.markup, "digest_menu") {
		t.Fatalf("accepted: %+v, want %q", got, want)
	}
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 5 AND is_subscribed AND digest_minute = 540 AND interval_minutes = 1440`)
	// Давня кнопка не повертає 09:00, якщо людина вже вибрала інший час.
	tapButtonForTest(t, a, 3, 5, "digest_at_450")
	if got := reply(4, 5, offer); !strings.HasPrefix(got.text, "*Зведення щодня о 07:30*") {
		t.Fatalf("accepted again: %+v", got)
	}
	if got := reply(5, 5, "alerts_set_BTC_70000_59160"); strings.Contains(got.markup, offer) {
		t.Errorf("offer in a chat with the summary: %+v", got)
	}

	// Один рівень: спершу запитання про інший бік, а ціни щоранку — звичайною кнопкою.
	if got := reply(10, 6, "alerts_set_BTC_65388_59160"); !strings.HasSuffix(got.text, "А якщо ціна піде вниз?") || !strings.Contains(got.markup, offer) {
		t.Errorf("one level: %+v", got)
	}
	if got := reply(11, 6, "alerts_both_BTC_65388_59160"); !strings.HasSuffix(got.text, question) {
		t.Errorf("second level: %+v", got)
	}
	// Хто не погодився, того більше не питаємо.
	if got := reply(12, 6, "alerts_set_BTC_70000_59160"); strings.Contains(got.markup, offer) || strings.Contains(got.text, question) {
		t.Errorf("third alert: %+v", got)
	}
	// Вимкнену раніше розсилку згода вмикає саме на 09:00, а не з давнім інтервалом.
	insertSubscriber(t, db, 7, false, 15, "ua", time.Now())
	reply(20, 7, offer)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 7 AND is_subscribed AND digest_minute = 540 AND interval_minutes = 1440`)
	// Запізніле натискання не скасовує новішу відписку.
	tapButtonForTest(t, a, 30, 7, "digest_off")
	tapButtonForTest(t, a, 25, 7, offer)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = 7 AND NOT is_subscribed`)
	// У групі нічого зайвого не пропонуємо.
	if got := reply(40, -8, "alerts_both_BTC_65388_59160"); strings.Contains(got.markup, offer) {
		t.Errorf("group: %+v", got)
	}

}

func TestIntegrationNewAndPriceCommandsOpenScreens(t *testing.T) {
	a, _, telegram := newDigestApp(t)
	for i, tc := range [][2]string{{"/new", "За яким рівнем стежити?"}, {"/price", "Написати, коли BTC зрушить на 5%?"}} {
		processOrderedUpdateForTest(t, a, commandUpdateWithID(1+i, 5, tc[0]))
		deliverAllRepliesForTest(t, a)
		if calls := telegram.take(); len(calls) != 1 || calls[0].method != "sendPhoto" || !strings.Contains(calls[0].text, tc[1]) {
			t.Errorf("%s: %+v", tc[0], calls)
		}
	}
	a.priceAlertsEnabled = false
	processOrderedUpdateForTest(t, a, commandUpdateWithID(9, 5, "/new"))
	deliverAllRepliesForTest(t, a)
	if calls := telegram.take(); len(calls) != 1 || !strings.Contains(calls[0].text, "Нові алерти зараз вимкнено") {
		t.Errorf("/new without alerts: %+v", calls)
	}
}

func TestIntegrationTurningDigestOffStopsPreparedOne(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	insertDigestForTest(t, db, 6, a.kyivMinute(time.Now()), "1 day")
	if n := createdForTest(t, a); n != 1 {
		t.Fatalf("created %d", n)
	}
	tapPhotoForTest(t, a, 20, 6, "digest_off")
	// Запізніла старіша кнопка не вмикає й не змінює розсилку.
	tapPhotoForTest(t, a, 15, 6, "digest_on")
	tapPhotoForTest(t, a, 16, 6, "digest_at_1080")
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM notification_jobs WHERE status = 'canceled'`)
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE NOT is_subscribed AND digest_minute <> 1080`)
	deliverAllNotificationsForTest(t, a)
	if calls := telegram.take(); len(calls) != 0 {
		t.Fatalf("canceled digest was sent: %+v", calls)
	}
}

func TestIntegrationDigestMovesToUpgradedGroup(t *testing.T) {
	a, db, _ := newDigestApp(t)
	insertDigestForTest(t, db, oldGroupID, 1080, "1 day")
	processOrderedUpdateForTest(t, a, groupUpgradeUpdate(1))
	assertSQLCount(t, db, 1, `SELECT COUNT(*) FROM subscribers WHERE chat_id = $1 AND digest_minute = 1080 AND is_subscribed`, newGroupID)
}

func TestIntegrationRejectedDigestCardArrivesAsSilentText(t *testing.T) {
	a, db, telegram := newDigestApp(t)
	telegram.reject = func(method string) string {
		if method == "sendPhoto" {
			return `{"ok":false,"error_code":400,"description":"Bad Request: not enough rights to send photos to the chat"}`
		}
		return ""
	}
	insertDigestForTest(t, db, 7, a.kyivMinute(time.Now()), "1 day")
	createdForTest(t, a)
	deliverAllNotificationsForTest(t, a)
	calls := telegram.take()
	if len(calls) != 2 || calls[1].method != "sendMessage" || !calls[1].silent || !strings.Contains(calls[1].text, "BTC *$62 274*") {
		t.Fatalf("fallback: %+v", calls)
	}
}
