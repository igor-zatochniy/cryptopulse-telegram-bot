#!/usr/bin/env bash
# Збирає останній коміт main і перезапускає стек, якщо всі перевірки GitHub зелені.
# Якщо нова версія не стартує, повертає попередню.
set -euo pipefail

stack=${1:-test}
repository=igor-zatochniy/cryptopulse-telegram-bot
root=/opt/cryptopulse
image=cryptopulse-telegram-bot
state="$root/state"
deployed="$state/$stack.deployed"
rejected="$state/$stack.rejected"

mkdir -p "$state"
exec 9>"$state/update.lock"
flock --nonblock 9 || exit 0

commit=$(git -C "$root/repo" ls-remote origin refs/heads/main | cut -f1)
[[ $commit =~ ^[0-9a-f]{40}$ ]] || { echo "cannot read the main branch" >&2; exit 1; }
if grep -qsx "$commit" "$deployed" "$rejected"; then
  exit 0
fi

checks=$(curl --fail --silent --show-error --max-time 20 \
  "https://api.github.com/repos/$repository/commits/$commit/check-runs?per_page=100" | python3 -I -c '
import json, sys
required = {"go checks", "golangci-lint", "postgres integration", "docker build", "secret scan"}
runs = {r["name"]: r["conclusion"] for r in json.load(sys.stdin)["check_runs"] if r["app"]["slug"] == "github-actions"}
results = [runs.get(name) for name in required]
print("passed" if all(r == "success" for r in results) else "running" if None in results else "failed")')
case $checks in
  running) exit 0 ;;
  failed)
    echo "$commit" >"$rejected"
    echo "checks of $commit failed, keeping the current version" >&2
    exit 1
    ;;
esac

git -C "$root/repo" fetch --quiet origin main
git -C "$root/repo" checkout --quiet --detach "$commit"
docker build --quiet --tag "$image:$commit" "$root/repo" >/dev/null

compose=(docker compose --file "$root/repo/deploy/hetzner/compose.$stack.yaml")
previous=$(cat "$deployed" 2>/dev/null || true)
docker tag "$image:$commit" "$image:$stack"
if "${compose[@]}" up --detach --wait --wait-timeout 120; then
  echo "$commit" >"$deployed"
  echo "$stack runs $commit"
  if [[ -n $previous ]]; then
    # Попередній образ лишається для відкату, старіші прибираємо.
    docker images "$image" --format '{{.Tag}}' | grep -E '^[0-9a-f]{40}$' | grep -vx -e "$commit" -e "$previous" |
      sed "s/^/$image:/" | xargs --no-run-if-empty docker rmi >/dev/null || true
  fi
  exit 0
fi

echo "$commit" >"$rejected"
echo "$stack did not start with $commit" >&2
if [[ -n $previous ]]; then
  docker tag "$image:$previous" "$image:$stack"
  "${compose[@]}" up --detach --wait --wait-timeout 120
  echo "$stack returned to $previous" >&2
fi
exit 1
