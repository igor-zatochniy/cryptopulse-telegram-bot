#!/usr/bin/env bash
# Вмикає щоденну зашифровану копію бази в Telegram і одразу надсилає першу. Можна запускати повторно.
set -euo pipefail
umask 077

root=/opt/cryptopulse
source=$root/repo/deploy/hetzner
environment=$root/live.env
settings=$root/daily-copy.env
# shellcheck source=telegram.sh
source "$source/telegram.sh"

if [[ ! -s $environment || -z $(read_env "$environment" OWNER_CHAT_ID) ]]; then
  echo "У $environment немає OWNER_CHAT_ID: невідомо, кому надсилати копію." >&2
  exit 1
fi
touch "$settings"
if ! command -v age >/dev/null; then
  echo 'Встановлюю age, програму для шифрування…'
  DEBIAN_FRONTEND=noninteractive apt-get install --yes --quiet age >/dev/null
fi

echo 'Символів не видно. Порожній рядок залишає попереднє значення.'
read -rsp 'Встав ВІДКРИТИЙ ключ, він починається з age1, і натисни Enter: ' recipient
echo
recipient=${recipient:-$(read_env "$settings" COPY_RECIPIENT)}
if [[ $recipient == AGE-SECRET-KEY-* ]]; then
  echo 'Це секретний ключ, йому не місце на сервері. Потрібен рядок, що починається з age1. Нічого не збережено.' >&2
  exit 1
fi
if [[ $recipient == age1pq1* ]]; then
  echo 'Це ключ нового типу, age на сервері його ще не розуміє. Створи звичайний: age-keygen -pq=false. Нічого не змінено.' >&2
  exit 1
fi
if [[ ! $recipient =~ ^age1[02-9a-z]{58}$ ]] || ! age --encrypt --recipient "$recipient" </dev/null >/dev/null 2>&1; then
  echo 'Це не схоже на відкритий ключ age. Нічого не змінено.' >&2
  exit 1
fi

read -rsp 'Встав адресу сигналу з Site Checker (без неї ніхто не помітить, що копії зникли): ' address
echo
address=${address:-$(read_env "$settings" COPY_SIGNAL_URL)}
if [[ -n $address && ! $address =~ ^https://[A-Za-z0-9.:-]+/[A-Za-z0-9/_-]+$ ]]; then
  echo 'Це не схоже на адресу сигналу. Вона починається з https:// і має код у кінці. Нічого не змінено.' >&2
  exit 1
fi
if [[ -n $address && $address == "$(read_env "$environment" HEALTH_SIGNAL_URL)" ]]; then
  echo 'Це адреса самого бота. Для копії додай у Site Checker окрему програму з ритмом Every day. Нічого не змінено.' >&2
  exit 1
fi

printf 'COPY_RECIPIENT=%s\nCOPY_SIGNAL_URL=%s\n' "$recipient" "$address" >"$settings.new"
mv "$settings.new" "$settings"
mkdir -p "$root/state"
install -m 644 "$source/cryptopulse-daily-copy.service" "$source/cryptopulse-daily-copy.timer" /etc/systemd/system/
systemctl daemon-reload

echo "Ключ ${recipient:0:10}…${recipient: -6} збережено. Надсилаю першу копію…"
if ! systemctl start cryptopulse-daily-copy.service; then
  echo 'Не вийшло. Причина:' >&2
  journalctl --unit cryptopulse-daily-copy --no-pager --lines 8 --output cat >&2
  exit 1
fi
systemctl enable --quiet --now cryptopulse-daily-copy.timer
echo 'Готово: перша копія в чаті з ботом, наступні приходитимуть щодня о 10:05.'
if [[ -z $address ]]; then
  echo 'Site Checker за копіями не стежить. Щоб додати його, запусти цю команду ще раз.'
fi
