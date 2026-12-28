#!/usr/bin/env bash
# Перевіряє розшифровану копію: відновлює її в тимчасову базу й порівнює з робочою. Робоча база не змінюється.
# Копію отримує через stdin, тому розшифрований файл ніде не лишається.
set -euo pipefail
umask 077
cd /

database=ethbot
trial=cryptopulse_copy_check
work=$(mktemp -d)
as_postgres() { runuser -u postgres -- "$@"; }
finish() {
  rm -rf "$work"
  as_postgres dropdb --if-exists "$trial" 2>/dev/null || true
}
trap finish EXIT

cat >"$work/base.dump"
start=$(head -c 21 "$work/base.dump" | tr -d '\0')
if [[ $start == age-encryption.org* ]]; then
  echo 'Копія ще зашифрована: спочатку її має відкрити age з твоїм ключем.' >&2
  exit 1
fi
if [[ $start != PGDMP* ]]; then
  echo 'Це не копія бази. Можливо, age не зміг її відкрити: дивись повідомлення вище.' >&2
  exit 1
fi

as_postgres dropdb --if-exists "$trial" 2>/dev/null
as_postgres createdb "$trial"
if ! as_postgres pg_restore --exit-on-error --dbname="$trial" <"$work/base.dump"; then
  echo 'Копія відкрилася, але не відновилася.' >&2
  exit 1
fi

count() { as_postgres psql --no-psqlrc --tuples-only --no-align --dbname "$1" --command "$2"; }
subscribers='SELECT count(*) FROM subscribers'
alerts="SELECT count(*) FROM price_alerts WHERE status = 'active'"
tables="SELECT count(*) FROM pg_tables WHERE schemaname = 'public'"
echo 'Копія справна, база відновилася повністю.'
echo "  Таблиць:          $(count "$trial" "$tables"), у робочій базі зараз $(count "$database" "$tables")"
echo "  Людей:            $(count "$trial" "$subscribers"), у робочій базі зараз $(count "$database" "$subscribers")"
echo "  Активних алертів: $(count "$trial" "$alerts"), у робочій базі зараз $(count "$database" "$alerts")"
echo 'Тимчасову базу видалено, робоча не змінювалася.'
