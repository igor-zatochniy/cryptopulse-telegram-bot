#!/usr/bin/env bash
# Повертає робочого бота на попередній хостинг: зупиняє його тут і знову вмикає webhook.
set -euo pipefail

root=/opt/cryptopulse
environment=$root/live.env
# shellcheck source=telegram.sh
source "$root/repo/deploy/hetzner/telegram.sh"

systemctl disable --quiet --now cryptopulse-update.timer 2>/dev/null || true
docker compose --file "$root/repo/deploy/hetzner/compose.live.yaml" down --timeout 45

url=$(cat "$root/webhook-url")
answer=$(telegram "$(read_env "$environment" TELEGRAM_APITOKEN)" setWebhook \
  --data-urlencode "url=$url" \
  --data-urlencode "secret_token@"<(read_env "$environment" WEBHOOK_SECRET_TOKEN | tr -d '\n') \
  --data-urlencode 'allowed_updates=["message","edited_message","callback_query","inline_query"]')
if [[ $(json_field ok <<<"$answer") != True ]]; then
  echo "Telegram не ввімкнув webhook: $(json_field description <<<"$answer")" >&2
  exit 1
fi
echo "Webhook знову ввімкнено: $url"
