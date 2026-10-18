//go:build integration

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestIntegrationNotificationRetryPersistsMultibyteError(t *testing.T) {
	db := setupIntegrationDB(t)
	app := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	ctx := context.Background()
	const chatID int64 = 910001
	insertSubscriber(t, db, chatID, true, 1, "ua", time.Now().Add(-time.Hour))

	if created, err := app.createCronNotificationJobs(ctx); err != nil || created != 1 {
		t.Fatalf("create notification job: created=%d, err=%v", created, err)
	}
	job, err := app.claimPendingNotificationJob(ctx)
	if err != nil || job == nil {
		t.Fatalf("claim notification job: job=%v, err=%v", job, err)
	}

	message := strings.Repeat("a", 499) + "\u044f"
	if err := app.markNotificationJobRetry(ctx, *job, errors.New(message)); err != nil {
		t.Fatalf("persist multibyte retry error: %v", err)
	}

	var status, lastError string
	var claimCleared bool
	if err := db.QueryRow(
		`SELECT status, last_error, claimed_until IS NULL AND claim_token IS NULL
		 FROM notification_jobs WHERE id = $1`,
		job.ID,
	).Scan(&status, &lastError, &claimCleared); err != nil {
		t.Fatalf("read notification retry: %v", err)
	}
	if status != "pending" || !claimCleared {
		t.Fatalf("retry status=%q, claim cleared=%v, want pending with no claim", status, claimCleared)
	}
	if lastError != strings.Repeat("a", 499) || !utf8.ValidString(lastError) {
		t.Fatalf("persisted error is not safely truncated: %q", lastError)
	}
	assertClaimCleared(t, db, chatID)
}

func TestIntegrationOldNotificationPreservesNewIntervalClock(t *testing.T) {
	db := setupIntegrationDB(t)
	app := newIntegrationApp(t, db, newFakeTelegramBot(t, nil))
	ctx := context.Background()
	const chatID int64 = 910002
	insertSubscriber(t, db, chatID, true, 1, "ua", time.Now().Add(-72*time.Hour))

	if created, err := app.createCronNotificationJobs(ctx); err != nil || created != 1 {
		t.Fatalf("create notification job: created=%d, err=%v", created, err)
	}
	if _, err := db.Exec(
		`UPDATE notification_jobs
		 SET scheduled_at = NOW() - INTERVAL '48 hours', next_attempt_at = NOW()
		 WHERE chat_id = $1`,
		chatID,
	); err != nil {
		t.Fatalf("prepare delayed notification: %v", err)
	}
	job, err := app.claimPendingNotificationJob(ctx)
	if err != nil || job == nil {
		t.Fatalf("claim notification job: job=%v, err=%v", job, err)
	}

	if err := app.processTelegramUpdateWithDB(ctx, db, languageCallbackUpdate(chatID, "set-daily-interval", "int_1440")); err != nil {
		t.Fatalf("change interval to 24 hours: %v", err)
	}
	assertSubscriberState(t, db, chatID, true, 1440, "ua")
	changedAt := selectLastSent(t, db, chatID)

	app.processNotificationJob(ctx, *job)
	waitForNotificationJobStatus(t, db, chatID, "sent")
	if got := selectLastSent(t, db, chatID); !got.Equal(changedAt) {
		t.Fatalf("old delivery changed last_sent: got %s, want %s", got, changedAt)
	}
	assertClaimCleared(t, db, chatID)
	if created, err := app.createCronNotificationJobs(ctx); err != nil || created != 0 {
		t.Fatalf("cron after old delivery: created=%d, err=%v, want no new jobs", created, err)
	}
}
