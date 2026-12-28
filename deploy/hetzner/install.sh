#!/usr/bin/env bash
# Готує сервер: копії робочої бази і тестовий стек. Робочий бот і чужі контейнери не змінюються.
# Безпечно запускати повторно.
set -euo pipefail
umask 077

root=/opt/cryptopulse
source=$root/repo/deploy/hetzner

install -d -m 755 "$root"
install -d -o postgres -g postgres -m 700 /var/backups/cryptopulse
install -m 644 "$source/cryptopulse-backup.service" "$source/cryptopulse-backup.timer" /etc/systemd/system/
systemctl daemon-reload
systemctl enable --quiet --now cryptopulse-backup.timer

if [[ ! -e $root/test.env ]]; then
  password=$(openssl rand -hex 24)
  cat >"$root/test-db.env" <<ENV
POSTGRES_USER=cryptopulse
POSTGRES_DB=cryptopulse
POSTGRES_PASSWORD=$password
ENV
  cat >"$root/test.env" <<ENV
DATABASE_URL=postgres://cryptopulse:$password@db:5432/cryptopulse?sslmode=disable
PORT=8080
PRICE_ALERTS_ENABLED=true
PRICE_CARDS_ENABLED=true
TELEGRAM_POLLING=true
WEBHOOK_SECRET_TOKEN=$(openssl rand -hex 24)
CRON_SECRET=$(openssl rand -hex 24)
METRICS_SECRET=$(openssl rand -hex 24)
ENV
fi

ln -sfn "$source/test-token.sh" /usr/local/sbin/cryptopulse-test-token
ln -sfn "$source/live-switch.sh" /usr/local/sbin/cryptopulse-live-switch
ln -sfn "$source/live-rollback.sh" /usr/local/sbin/cryptopulse-live-rollback
ln -sfn "$source/health-signal.sh" /usr/local/sbin/cryptopulse-health-signal
ln -sfn "$source/daily-copy-setup.sh" /usr/local/sbin/cryptopulse-daily-copy
docker build --quiet --tag cryptopulse-telegram-bot:test "$root/repo" >/dev/null
echo 'ready: run cryptopulse-test-token to start the test bot'
