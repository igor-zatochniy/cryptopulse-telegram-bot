#!/usr/bin/env bash
# Надсилає власнику в Telegram зашифровану копію робочої бази. Запускає cryptopulse-daily-copy.timer.
# На сервері є лише відкритий ключ: зашифрувати ним можна, а відкрити копію — ні.
set -euo pipefail
umask 077
cd /

database=ethbot
# Бот не може видалити своє повідомлення, старше за 48 годин, але може замінити в ньому файл.
# Тому в чаті лежать лише останні копії: нова стає на місце найстарішої.
keep=14
# Бот може надіслати файл до 50 МБ.
max_bytes=49000000
root=/opt/cryptopulse
environment=$root/live.env
settings=$root/daily-copy.env
messages=$root/state/daily-copy.messages
# shellcheck source=telegram.sh
source "$root/repo/deploy/hetzner/telegram.sh"

token=$(read_env "$environment" TELEGRAM_APITOKEN)
chat=$(read_env "$environment" OWNER_CHAT_ID)
recipient=$(read_env "$settings" COPY_RECIPIENT)
address=$(read_env "$settings" COPY_SIGNAL_URL)

work=$(mktemp -d)
problem='копія бази не створилася'
finish() {
  local code=$?
  rm -rf "$work"
  if ((code != 0)); then
    echo "$problem" >&2
    signal "$address" "$problem" || true
  fi
}
trap finish EXIT

runuser -u postgres -- pg_dump --format=custom --dbname="$database" >"$work/base.dump"
contents=$(pg_restore --list "$work/base.dump")
if [[ $contents != *'TABLE DATA public subscribers'* ]]; then
  problem='у копії бази немає підписників'
  exit 1
fi

problem='копія бази не зашифрувалася'
name="cryptopulse_$(TZ=Europe/Kyiv date +%Y-%m-%d_%H-%M).dump.age"
age --encrypt --recipient "$recipient" --output "$work/$name" "$work/base.dump"
rm "$work/base.dump"
size=$(stat -c %s "$work/$name")
if ((size > max_bytes)); then
  problem='копія бази завелика для Telegram'
  exit 1
fi

problem='копія бази не дійшла до Telegram'
caption="Копія бази за $(TZ=Europe/Kyiv date '+%d.%m.%Y, %H:%M'), $(((size + 1023) / 1024)) КБ. Зашифрована: відкриває лише твій ключ."
printf '{"type":"document","media":"attach://copy","caption":"%s"}' "$caption" >"$work/media.json"
mkdir -p "$root/state"
touch "$messages"

# deliver: одна спроба. Друкує номер повідомлення, у якому тепер лежить копія.
deliver() {
  local answer oldest
  while (($(wc -l <"$messages") >= keep)); do
    oldest=$(head -n 1 "$messages")
    answer=$(telegram "$token" editMessageMedia --max-time 300 --form "chat_id=$chat" --form "message_id=$oldest" \
      --form "media=<$work/media.json" --form "copy=@$work/$name") || return 1
    if [[ $(json_field ok <<<"$answer") == True ]]; then
      sed -i 1d "$messages"
      echo "$oldest"
      return 0
    fi
    # Повідомлення вже немає в чаті: забуваємо його й надсилаємо копію окремо.
    [[ $(json_field error_code <<<"$answer") == 400 ]] || return 1
    sed -i 1d "$messages"
  done
  answer=$(telegram "$token" sendDocument --max-time 300 --form "chat_id=$chat" --form 'disable_notification=true' \
    --form-string "caption=$caption" --form "document=@$work/$name") || return 1
  [[ $(json_field ok <<<"$answer") == True ]] || return 1
  json_field result.message_id <<<"$answer"
}

message=
for pause in 0 60 300 600; do
  sleep "$pause"
  if message=$(deliver) && [[ -n $message ]]; then
    break
  fi
  message=
  echo 'Telegram не прийняв копію, спробую ще раз' >&2
done
[[ -n $message ]] || exit 1
echo "$message" >>"$messages"

echo "sent $name ($size bytes)"
signal "$address" || echo 'the copy is sent, but the signal is not' >&2
