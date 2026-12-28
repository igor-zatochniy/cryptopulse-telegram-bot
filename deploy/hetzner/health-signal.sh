#!/usr/bin/env bash
# Приймає адресу сигналу з Site Checker і перезапускає з нею робочого бота. Порожня відповідь вимикає сигнал.
set -euo pipefail
umask 077

root=/opt/cryptopulse
environment=$root/live.env
container=cryptopulse-bot-1

if [[ ! -s $environment ]]; then
  echo 'Робочого бота на цьому сервері немає.' >&2
  exit 1
fi
read -rsp 'Встав адресу сигналу з Site Checker і натисни Enter (символів не видно): ' address
echo
if [[ -n $address && ! $address =~ ^https://[A-Za-z0-9.:-]+/[A-Za-z0-9/_-]+$ ]]; then
  echo 'Це не схоже на адресу сигналу. Вона починається з https:// і має код у кінці. Нічого не змінено.' >&2
  exit 1
fi

# Автоматичне оновлення не має перезапускати бота одночасно з нами.
mkdir -p "$root/state"
exec 9>"$root/state/update.lock"
flock --wait 300 9 || { echo 'Зараз триває оновлення бота. Спробуй за кілька хвилин.' >&2; exit 1; }

cp "$environment" "$environment.old"
sed '/^HEALTH_SIGNAL_URL=/d' "$environment.old" >"$environment.new"
if [[ -n $address ]]; then
  printf 'HEALTH_SIGNAL_URL=%s\n' "$address" >>"$environment.new"
fi
mv "$environment.new" "$environment"

restart() {
  docker compose --file "$root/repo/deploy/hetzner/compose.live.yaml" up --detach --force-recreate --wait --wait-timeout 120
}
echo 'Перезапускаю бота…'
if ! restart; then
  mv "$environment.old" "$environment"
  restart
  echo 'Бот не запустився з цією адресою, повернув попередні налаштування.' >&2
  exit 1
fi
rm -f "$environment.old"
if [[ -z $address ]]; then
  echo 'Готово: сигнал вимкнено.'
  exit 0
fi

echo 'Чекаю на перший сигнал…'
for _ in {1..60}; do
  log=$(docker logs "$container" 2>&1)
  if grep -q 'health signal accepted' <<<"$log"; then
    echo 'Готово: Site Checker прийняв перший сигнал.'
    exit 0
  fi
  if grep -q 'health signal was not accepted' <<<"$log"; then
    break
  fi
  sleep 3
done
echo 'Бот працює, але сигнал не дійшов. Причина в журналі:' >&2
docker logs "$container" 2>&1 | grep -i 'health' | tail -n 5 >&2 || true
exit 1
