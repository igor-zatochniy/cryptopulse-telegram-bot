#!/usr/bin/env bash
# Спільні функції скриптів. Токен передаємо curl через stdin, щоб його не було видно в списку процесів.

# telegram TOKEN METHOD [curl-параметри...]
telegram() {
  local token=$1 method=$2
  shift 2
  printf 'url = "https://api.telegram.org/bot%s/%s"\n' "$token" "$method" | curl --silent --max-time 15 --config - "$@"
}

# json_field PATH: значення з відповіді Telegram, наприклад result.username
json_field() {
  python3 -I -c '
import json, sys
value = json.load(sys.stdin)
for key in sys.argv[1].split("."):
    value = value.get(key, "") if isinstance(value, dict) else ""
print(value)' "$1"
}

# read_env FILE NAME
read_env() {
  sed -n "s/^$2=//p" "$1" | tail -n 1
}

# signal ADDRESS [PROBLEM]: сигнал для Site Checker, що все гаразд, або назва проблеми. Без адреси нічого не робить.
# Адреса — секрет, тому її теж передаємо через stdin.
signal() {
  local address=$1 problem=${2:-}
  [[ -n $address ]] || return 0
  if [[ -n $problem ]]; then
    printf 'url = "%s/fail"\n' "$address"
  else
    printf 'url = "%s"\n' "$address"
  fi | curl --silent --show-error --fail --max-time 15 --retry 4 --retry-all-errors --output /dev/null --config - \
    ${problem:+--data-raw "$problem"}
}
