#!/usr/bin/env bash
# Приймає токен ТЕСТОВОГО бота, перевіряє його в Telegram і запускає тестовий стек.
set -euo pipefail
umask 077

live_bot=btc_eth_usdt_bot
environment=/opt/cryptopulse/test.env

read -rsp 'Встав токен тестового бота і натисни Enter (символів не видно): ' token
echo
if [[ ! $token =~ ^[0-9]{6,12}:[A-Za-z0-9_-]{30,50}$ ]]; then
  echo 'Це не схоже на токен. Скопіюй його з @BotFather ще раз.' >&2
  exit 1
fi

# Адресу з токеном передаємо через stdin, щоб її не було видно в списку процесів.
username=$(printf 'url = "https://api.telegram.org/bot%s/getMe"\n' "$token" |
  curl --silent --max-time 15 --config - |
  python3 -I -c 'import json, sys; print(json.load(sys.stdin).get("result", {}).get("username", ""))')
if [[ -z $username ]]; then
  echo 'Telegram не прийняв цей токен.' >&2
  exit 1
fi
if [[ ${username,,} == "$live_bot" ]]; then
  echo "Це токен робочого бота @$live_bot. Потрібен окремий тестовий бот, нічого не змінено." >&2
  exit 1
fi

grep -v '^TELEGRAM_APITOKEN=' "$environment" >"$environment.new"
printf 'TELEGRAM_APITOKEN=%s\n' "$token" >>"$environment.new"
mv "$environment.new" "$environment"
echo "Токен @$username збережено, запускаю бота…"
docker compose --file /opt/cryptopulse/repo/deploy/hetzner/compose.test.yaml up --detach --wait --wait-timeout 120 --quiet-pull
echo "Готово: https://t.me/$username"
