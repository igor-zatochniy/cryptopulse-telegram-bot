#!/usr/bin/env bash
# Переводить робочого бота на цей сервер. Якщо він не стартує, webhook повертається і працює попередній хостинг.
set -euo pipefail
umask 077

live_bot=btc_eth_usdt_bot
database=ethbot
owner_role=ethbot_user
app_role=cryptopulse_app
subnet=172.30.57.0/24
root=/opt/cryptopulse
source=$root/repo/deploy/hetzner
environment=$root/live.env
# shellcheck source=telegram.sh
source "$source/telegram.sh"

read -rsp 'Токен робочого бота (символів не видно): ' token
echo
username=$(telegram "$token" getMe | json_field result.username)
if [[ ${username,,} != "$live_bot" ]]; then
  echo "Це не токен @$live_bot. Нічого не змінено." >&2
  exit 1
fi
webhook_url=$(telegram "$token" getWebhookInfo | json_field result.url)
read -rsp 'WEBHOOK_SECRET_TOKEN з Koyeb, потрібен лише для повернення назад: ' webhook_secret
echo
if [[ ! $webhook_secret =~ ^[A-Za-z0-9_-]{1,256}$ ]]; then
  echo 'Це не схоже на WEBHOOK_SECRET_TOKEN. Нічого не змінено.' >&2
  exit 1
fi
if [[ -n $webhook_url ]]; then
  # Порожній update бот відхиляє з кодом 400, а чужий секрет — з кодом 401.
  code=$(printf 'url = "%s"\nheader = "X-Telegram-Bot-Api-Secret-Token: %s"\n' "$webhook_url" "$webhook_secret" |
    curl --silent --max-time 60 --output /dev/null --write-out '%{http_code}' --data '{}' --config -)
  if [[ $code != 400 ]]; then
    echo "Попередній хостинг не прийняв цей секрет (код $code), повернутися назад було б неможливо. Нічого не змінено." >&2
    exit 1
  fi
fi

echo 'Копія бази…'
systemctl start cryptopulse-backup.service

echo 'Доступ бота до бази…'
password=$(openssl rand -hex 24)
cd /
sudo -u postgres psql --quiet --set ON_ERROR_STOP=1 --dbname "$database" <<SQL
SET client_min_messages = warning;
DO \$\$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '$app_role') THEN
    CREATE ROLE $app_role LOGIN IN ROLE $owner_role;
  END IF;
END \$\$;
ALTER ROLE $app_role PASSWORD '$password';
ALTER ROLE $app_role IN DATABASE $database SET role = '$owner_role';
SQL
hba=$(sudo -u postgres psql -Atc 'SHOW hba_file')
rule="hostssl $database $app_role $subnet scram-sha-256"
if ! grep -qxF "$rule" "$hba"; then
  printf '\n%s\n' "$rule" >>"$hba"
  sudo -u postgres psql -Atqc 'SELECT pg_reload_conf()' >/dev/null
fi

owner_chat=$(read_env "$environment" OWNER_CHAT_ID 2>/dev/null || true)
health_signal=$(read_env "$environment" HEALTH_SIGNAL_URL 2>/dev/null || true)
cat >"$environment" <<ENV
DATABASE_URL=postgres://$app_role:$password@host.docker.internal:5432/$database?sslmode=require
PORT=8080
PRICE_ALERTS_ENABLED=true
PRICE_CARDS_ENABLED=true
TELEGRAM_POLLING=true
TELEGRAM_APITOKEN=$token
OWNER_CHAT_ID=$owner_chat
HEALTH_SIGNAL_URL=$health_signal
WEBHOOK_SECRET_TOKEN=$webhook_secret
CRON_SECRET=$(openssl rand -hex 24)
METRICS_SECRET=$(openssl rand -hex 24)
ENV
if [[ -n $webhook_url ]]; then
  echo "$webhook_url" >"$root/webhook-url"
fi

echo 'Збираю і запускаю бота…'
rm -f "$root/state/live.deployed" "$root/state/live.rejected"
webhook_removed() {
  for _ in {1..20}; do
    [[ -z $(telegram "$token" getWebhookInfo | json_field result.url) ]] && return 0
    sleep 1
  done
  return 1
}
if ! "$source/update.sh" live || [[ ! -s $root/state/live.deployed ]] || ! webhook_removed; then
  echo 'Бот тут не запустився, повертаю попередній хостинг.' >&2
  "$source/live-rollback.sh"
  exit 1
fi

install -m 644 "$source/cryptopulse-update.service" "$source/cryptopulse-update.timer" /etc/systemd/system/
systemctl daemon-reload
systemctl enable --quiet --now cryptopulse-update.timer
echo "Готово: @$live_bot працює на цьому сервері."
