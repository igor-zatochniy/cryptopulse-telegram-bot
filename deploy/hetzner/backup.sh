#!/usr/bin/env bash
# Копія робочої бази. Запускає cryptopulse-backup.timer від користувача postgres.
set -euo pipefail
umask 077

database=ethbot
directory=/var/backups/cryptopulse
keep_days=14

file="$directory/auto_$(date -u +%Y%m%d_%H%M%S).dump"
trap 'rm -f "$file.part"' EXIT

pg_dump --format=custom --dbname="$database" --file="$file.part"
contents=$(pg_restore --list "$file.part")
if [[ $contents != *'TABLE DATA public subscribers'* ]]; then
  echo 'the backup has no subscribers table' >&2
  exit 1
fi
mv "$file.part" "$file"

# Видаляємо лише автоматичні копії: зроблені вручну залишаються.
find "$directory" -maxdepth 1 -name 'auto_*.dump' -mtime "+$keep_days" -delete
echo "saved $file ($(stat -c %s "$file") bytes)"
