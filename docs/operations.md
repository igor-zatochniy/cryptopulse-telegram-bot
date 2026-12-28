# Operations Runbook

Цей документ описує базову експлуатацію CryptoPulse Telegram Bot у production-середовищі.

Мета runbook: швидко зрозуміти, як безпечно деплоїти сервіс, перевіряти його стан, захищати PostgreSQL, робити backup/restore і діяти під час інцидентів.

## Архітектура Production

```text
Telegram Webhook
        |
        v
Koyeb Web Service  --->  Telegram Bot API
        |
        +----------->  Binance Public API (WebSocket + REST)
        |
        v
Hetzner PostgreSQL
```

Основні компоненти:

- `Koyeb Web Service` запускає Docker-образ застосунку.
- `Hetzner PostgreSQL` зберігає підписників, налаштування мов, інтервали сповіщень, кеш цін, webhook inbox і cron outbox.
- `cron-job.org` викликає `POST /cron` за розкладом.
- Telegram викликає `POST /webhook`.
- `/ready` перевіряє доступність PostgreSQL.
- `/metrics` віддає Prometheus-метрики за Bearer authentication.

## Production Placeholders

У командах нижче використовуйте власні значення:

```text
<service-domain>             Koyeb domain застосунку
<hetzner_server_ip>          IPv4 адреса сервера з PostgreSQL
<current_koyeb_egress_ip>    поточний outbound IP Koyeb, який бачить PostgreSQL
<database_name>              назва production-бази PostgreSQL
<backup_file>                шлях до backup-файлу PostgreSQL
```

Не комітьте реальні secrets, database URLs, Telegram tokens або cron tokens.

## Deployment Checklist

Перед деплоєм:

- Відкрити pull request і переконатися, що CI green до merge в `main`.
- Перевірити, що `.env.example` не містить реальних секретів.
- Перевірити, що `METRICS_SECRET` заданий окремо та відрізняється від `CRON_SECRET`.
- Для schema changes зробити backup PostgreSQL до merge.
- Переконатися, що нова migration є backward-compatible для поточної версії сервісу.
- Merge в `main` і дочекатися нового Koyeb deployment.
- Перевірити в startup logs успішне застосування migrations та schema verification.
- Перевірити `/live`, `/ready`, `/metrics`.
- Перевірити, що cron-job.org отримує `202 Accepted` після створення jobs або `200 OK`, якщо нових jobs немає.

## Deployment Order

Правильний порядок для змін, які зачіпають database schema:

```text
1. Green CI on pull request
2. Backup PostgreSQL
3. Merge backward-compatible migration and code
4. Koyeb starts the new image
5. New instance: migrate -> verify schema -> start HTTP
6. Koyeb readiness succeeds and replaces the old deployment
7. Check /metrics and cron execution logs
```

У поточній Koyeb Git-driven схемі немає окремого release job. Тому migration set вбудований у той самий binary, який запускає сервіс. PostgreSQL advisory lock не дозволяє кільком новим replicas одночасно змінювати schema. HTTP server і `/ready` запускаються тільки після `goose up` та `VerifySchema`.

Цей порядок безпечний лише для expand/backward-compatible migrations. Не видаляйте columns, constraints або значення, які ще використовує попередній deployment. Destructive contract migration виконуйте окремо після повного переходу коду та перевіреного backup.

## Database Migrations

SQL-файли в `migrations/` вбудовуються в application binary. На startup застосунок автоматично:

1. підключається до PostgreSQL;
2. отримує session-level advisory lock для migration process;
3. застосовує всі pending Goose migrations;
4. перевіряє required tables і columns;
5. лише після цього запускає HTTP server.

Для ручної перевірки або аварійного адміністрування з безпечного admin host:

```bash
go install github.com/pressly/goose/v3/cmd/goose@v3.25.0
goose -dir migrations postgres "$DATABASE_URL" status
goose -dir migrations postgres "$DATABASE_URL" up
```

Помилка `database migration failed` означає, що pending migration не застосувалася. Помилка `database schema incompatible` означає, що migration set не створив schema, потрібну поточному binary. В обох випадках новий instance не стане ready; не виконуйте `goose fix` або ручне оновлення `goose_db_version` без аналізу причини.

Якщо production DB раніше вже отримала схему через старий ручний SQL-файл, startup migration зафіксує сумісний стан у `goose_db_version`. Якщо migration зупиниться через дублікати або неконсистентні дані, не форсуйте версію вручну: спочатку виправте дані або відновіть backup.

Якщо міграції потрібно запустити вручну на сервері Hetzner, спочатку склонуйте або оновіть репозиторій із актуальним каталогом `migrations`, потім виконайте ті самі `goose` команди з production `DATABASE_URL`.

Правило для підтримки схеми: вже застосовані migration-файли не редагуються після деплою. Нова зміна схеми завжди отримує наступний вільний номер.

Після міграції перевірте ключові таблиці:

```bash
sudo -u postgres psql -d <database_name> -c "\dt"
sudo -u postgres psql -d <database_name> -c "\d subscribers"
sudo -u postgres psql -d <database_name> -c "\d market_prices"
sudo -u postgres psql -d <database_name> -c "\d notification_jobs"
sudo -u postgres psql -d <database_name> -c "\d telegram_updates"
sudo -u postgres psql -d <database_name> -c "\d telegram_replies"
```

## PostgreSQL Firewall

PostgreSQL не має бути відкритим для всього інтернету.

Небезпечний стан:

```text
5432/tcp ALLOW Anywhere
```

Бажаний стан:

```text
5432/tcp дозволений лише для trusted egress IP або private/VPN path
```

Перевірити, хто слухає порт `5432`:

```bash
sudo ss -tulpn | grep ':5432'
```

Перевірити активні PostgreSQL connections:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT client_addr, usename, application_name, state, count(*) FROM pg_stat_activity WHERE datname='<database_name>' GROUP BY client_addr, usename, application_name, state ORDER BY count(*) DESC;"
```

Приклад iptables hardening для поточного Koyeb egress IP:

```bash
sudo iptables -I INPUT 1 -i eth0 -p tcp -s <current_koyeb_egress_ip> --dport 5432 -m comment --comment "ALLOW postgres from Koyeb current egress" -j ACCEPT
sudo iptables -I INPUT 2 -i eth0 -p tcp --dport 5432 -m comment --comment "DROP public postgres" -j DROP
sudo ip6tables -I INPUT 1 -i eth0 -p tcp --dport 5432 -m comment --comment "DROP public postgres ipv6" -j DROP
```

Перевірити правила:

```bash
sudo iptables -L INPUT -n -v --line-numbers | grep 5432
sudo ip6tables -L INPUT -n -v --line-numbers | grep 5432
```

Зберегти правила після перевірки:

```bash
sudo netfilter-persistent save
sudo netfilter-persistent reload
```

Якщо Koyeb змінить outbound IP, `/ready` почне повертати error. У такому випадку потрібно оновити allow-rule для нового egress IP або перейти на managed PostgreSQL/private networking/static egress.

## Перевірка сертифіката PostgreSQL

`sslmode=require` шифрує трафік, але не перевіряє, що на іншому кінці саме ваш сервер. Якщо з'єднання
Koyeb -> Hetzner проходить через public internet, використовуйте `sslmode=verify-full`.

Не змінюйте режим до підготовки сертифіката: інакше застосунок не підключиться до БД і не стартує.

1. Сертифікат PostgreSQL має містити саме той hostname або IP, який указано в `DATABASE_URL`.
2. Якщо сертифікат видав public CA, додаткові файли не потрібні: distroless image містить системні CA.
3. Для власного CA додайте його сертифікат у контейнер як файл і вкажіть шлях через `sslrootcert`.
4. Перевірте параметри до redeploy і лише потім оновіть `DATABASE_URL` у Koyeb:

```bash
psql "postgres://<user>@<database_host>:5432/<database_name>?sslmode=verify-full&sslrootcert=<ca_file>" -c "SELECT 1;"
```

Для rollback поверніть попередній `DATABASE_URL`.

## Backup

Робіть backup перед кожною schema migration і перед ризиковими змінами firewall/networking.

На Hetzner:

```bash
sudo install -d -o postgres -g postgres -m 0700 /var/backups/cryptopulse
sudo -u postgres pg_dump -Fc -d <database_name> -f /var/backups/cryptopulse/cryptopulse_YYYYMMDD_HHMM.dump
```

Перевірити, що backup створився:

```bash
sudo -u postgres pg_restore --list /var/backups/cryptopulse/cryptopulse_YYYYMMDD_HHMM.dump > /dev/null
sudo ls -lh /var/backups/cryptopulse
```

Рекомендації:

- зберігати кілька останніх backup-файлів;
- копіювати backup за межі сервера: див. [Копія бази поза сервером](#копія-бази-поза-сервером);
- тестувати restore на окремій тестовій базі;
- не зберігати backup у Git.

## Restore

Перед restore переконайтеся, що це правильна база і правильний backup.

Приклад безпечної перевірки restore у тимчасовій базі:

```bash
sudo -u postgres createdb <temporary_database_name>
sudo -u postgres pg_restore --exit-on-error -d <temporary_database_name> /var/backups/cryptopulse/<backup_file>
```

Спочатку виконуйте restore у тимчасову базу. Не використовуйте `--clean` для production-бази без окремого підтвердженого плану відновлення.

Після restore:

```bash
sudo -u postgres psql -d <temporary_database_name> -c "SELECT COUNT(*) FROM subscribers;"
sudo -u postgres psql -d <temporary_database_name> -c "SELECT COUNT(*) FROM market_prices;"
sudo -u postgres dropdb <temporary_database_name>
```

## Сервер Hetzner

Файли лежать у `deploy/hetzner`. Перший запуск:

```bash
git clone https://github.com/igor-zatochniy/cryptopulse-telegram-bot /opt/cryptopulse/repo
/opt/cryptopulse/repo/deploy/hetzner/install.sh
```

`install.sh` можна запускати повторно. Він не змінює робочого бота, PostgreSQL і чужі контейнери, а готує:

- `cryptopulse-backup.timer`: копія робочої бази кожні шість годин у `/var/backups/cryptopulse/auto_*.dump`, зберігається 14 днів. Копії, зроблені вручну, не видаляються. Останній результат: `systemctl status cryptopulse-backup`.
- тестовий стек `cryptopulse-test`: окремий бот з окремою порожньою базою, без відкритих портів.

Тестовий стек запускає команда `cryptopulse-test-token`. Вона просить токен тестового бота, перевіряє його в Telegram і відмовляється від токена робочого бота. Токен зберігається лише в `/opt/cryptopulse/test.env`.

`update.sh test` збирає останній коміт `main`, але тільки якщо всі перевірки GitHub зелені. Коли нова версія не стартує, повертається попередня.

Робочого бота переводить на сервер команда `cryptopulse-live-switch`. Вона просить токен і `WEBHOOK_SECRET_TOKEN` попереднього хостингу, робить копію бази, створює окрему роль `cryptopulse_app` з доступом лише з підмережі бота, збирає й запускає його. Якщо бот не стартує, webhook повертається автоматично. Щоб повернутися вручну, виконайте `cryptopulse-live-rollback`; попередній хостинг у цей час має працювати.

Після переведення `cryptopulse-update.timer` кожні дві хвилини перевіряє `main` і сам ставить нову версію. Журнал: `journalctl -u cryptopulse-update`, журнал бота: `docker logs cryptopulse-bot-1`.

### Сигнал про збій

`/ready` перевіряє лише базу й не помічає, що ціни застигли або Telegram мовчить. Тому бот сам щохвилини викликає секретну адресу `HEALTH_SIGNAL_URL`, але тільки якщо:

- база даних відповідає;
- ціни всіх монет оновлювалися не більше двох хвилин тому;
- `getUpdates` успішно відповідав не більше двох хвилин тому (у режимі webhook не перевіряється).

Якщо щось із цього не так, бот надсилає причину на ту саму адресу з `/fail`. Якщо процес зупинився або завис, сигнали зникають. В обох випадках власнику пише [Site Checker](https://github.com/igor-zatochniy/site-checker#programs-that-report-by-themselves): про названу причину приблизно за 3 хвилини, про тишу за 5.

1. У Site Checker натисніть **Add sites**, потім **Watch it by its signals**. Назва `CryptoPulse`, ритм **Every minute**. Скопіюйте адресу.
2. На сервері виконайте `/opt/cryptopulse/repo/deploy/hetzner/health-signal.sh` і вставте адресу. Скрипт збереже її в `/opt/cryptopulse/live.env`, перезапустить бота й дочекається першого сигналу. Якщо бот не запуститься, повернуться попередні налаштування.

Після повторного запуску `install.sh` той самий скрипт доступний як `cryptopulse-health-signal`. Порожня відповідь вимикає сигнал. Адресу не публікуйте: хто її знає, той може надсилати сигнали замість бота. Перед плановими роботами поставте CryptoPulse у Site Checker на паузу.

Адреса має бути доступна з контейнера, тому Site Checker потрібен домен. Так само працює адреса перевірки Healthchecks.io.

### Копія бази поза сервером

`cryptopulse-daily-copy.timer` щодня о 10:05 за Києвом робить свіжу копію бази, шифрує її та надсилає без звуку в чат власника (`OWNER_CHAT_ID`) від імені бота. Якщо сервер зникне разом із копіями на ньому, база відновлюється з цього файлу.

- **Ключі.** Копію шифрує [age](https://github.com/FiloSottile/age) відкритим ключем. Секретний ключ створюють на своєму комп'ютері, і на сервер він не потрапляє: той, хто зламає сервер або Telegram, копію не прочитає. Якщо секретний ключ загубити, копії не відкриє ніхто, тому зберігайте його у двох місцях, але не в Telegram.
- **Скільки зберігається.** У чаті лежать 14 останніх копій. Бот не може видаляти свої повідомлення, старші за 48 годин, тому нова копія замінює файл у найстарішому повідомленні. Найновішу шукайте за датою в назві: профіль чату → «Файли».
- **Хто стежить.** Після надсилання скрипт викликає адресу з Site Checker, а в разі збою передає причину. Якщо копії немає 26 годин, власник отримує повідомлення.
- **Обмеження.** Бот може надіслати файл до 50 МБ. Про більшу копію прийде повідомлення «копія бази завелика для Telegram».

Увімкнути:

1. На своєму комп'ютері створіть ключ. У Windows:

   ```powershell
   winget install --id FiloSottile.age
   # у новому вікні PowerShell
   age-keygen "-pq=false" -o "$HOME\cryptopulse-copy-key.txt"
   ```

   Команда покаже відкритий ключ, він починається з `age1`. Без `-pq=false` нові версії age створюють ключ `age1pq…`, якого age з Ubuntu ще не розуміє.
2. У Site Checker додайте програму `Копія бази CryptoPulse` з ритмом **Every day** і скопіюйте адресу.
3. На сервері виконайте `/opt/cryptopulse/repo/deploy/hetzner/daily-copy-setup.sh`, вставте відкритий ключ і адресу. Скрипт встановить age, одразу надішле першу копію та ввімкне таймер. Його можна запускати повторно, порожня відповідь залишає попереднє значення.

Перевірити копію: збережіть файл із чату й виконайте на своєму комп'ютері в `cmd` (PowerShell 5 псує двійкові дані між командами):

```bat
age -d -i %USERPROFILE%\cryptopulse-copy-key.txt copy.dump.age | ssh root@<hetzner_server_ip> /opt/cryptopulse/repo/deploy/hetzner/daily-copy-check.sh
```

Скрипт відновить копію в тимчасову базу, порівняє її з робочою і видалить. Робоча база не змінюється, розшифрований файл ніде не лишається. Повторюйте перевірку раз на кілька місяців.

Відновити базу на новому сервері: розшифруйте файл (`age -d -i <ключ> -o base.dump copy.dump.age`), створіть роль `ethbot_user` і порожню базу, далі дійте за розділом [Restore](#restore).

Надіслати копію поза розкладом: `systemctl start cryptopulse-daily-copy`. Журнал: `journalctl -u cryptopulse-daily-copy`. Вимкнути: `systemctl disable --now cryptopulse-daily-copy.timer`, а програму в Site Checker поставте на паузу.

### Режим без webhook

Без webhook бот працює в режимі `TELEGRAM_POLLING=true`: сам забирає повідомлення і щохвилини створює заплановані повідомлення. Одночасно в цьому режимі має працювати лише один екземпляр з одним токеном.

## Health Checks

Liveness:

```bash
curl -fsS https://<service-domain>/live
```

Readiness:

```bash
curl -fsS https://<service-domain>/ready
```

Очікування:

- `/live` повертає `200 OK`, якщо процес живий.
- `/ready` повертає `200 OK`, якщо PostgreSQL доступний.
- Якщо `/live` OK, але `/ready` fail, проблема майже напевно в DB/network/firewall/DATABASE_URL.

## Integration Tests

PostgreSQL integration tests запускаються окремим CI job. У CI вони використовують PostgreSQL service через `INTEGRATION_DATABASE_URL`; локально без цієї змінної вони використовують `testcontainers-go` і потребують Docker. Перед integration tests CI також застосовує `goose` migrations до чистого PostgreSQL:

```bash
go test -tags=integration ./...
```

Вони перевіряють:

- сценарій `setlang` до `/subscribe`;
- `/interval` для неактивного та активного підписника;
- cron claim/release;
- оновлення `last_sent` тільки після успішної Telegram-доставки;
- permanent Telegram error -> unsubscribe;
- transient Telegram error -> retry later без оновлення `last_sent`;
- exhausted transient errors -> тимчасовий cooldown через `delivery_suspended_until`.
- ціновий алерт переживає недоступність Telegram і завершується помилкою лише після 24-годинного вікна.
- перетворення групи на супергрупу: підписка, алерти й недоставлені повідомлення переходять на новий chat ID.
- webhook не чекає спільний рядок `telegram_update_stream`, а епоха змінюється один раз навіть за паралельних updates.
- unsubscribe cancellation: активний scheduled job переходить у `canceled` і не надсилається після підтвердження відписки.
- notification outbox retention: `sent` і `canceled` jobs 30 днів, `failed` jobs 90 днів.
- telegram webhook inbox: update зберігається до `200 OK`, worker переводить його в `processed`.
- telegram reply outbox: send/edit відповіді фіксуються до `processed` і повторюються незалежно від команди.
- telegram update atomicity: mutation підписника відкочується, якщо reply outbox або inbox completion не можуть бути зафіксовані в тій самій транзакції.
- telegram shard routing: 64 постійні logical shards розподіляються між змінною кількістю workers.
- telegram webhook ordering: відкритий earlier update блокує claim пізнішого update того самого chat, а PostgreSQL advisory lock не дає двом replicas одночасно обробляти один chat.
- language settings: мова читається напряму з PostgreSQL, тому replicas не тримають застаріле локальне значення.
- notification ownership: outbox worker завершує job тільки з актуальним `claim_token`.
- stale workers: фіналізація inbox/outbox job дозволена тільки для поточного `attempts`, тому застарілий worker не перезаписує новий claim.
- telegram inbox retention: `processed` updates 7 днів, `failed` updates 30 днів.
- telegram reply retention: `sent` replies 7 днів, `failed` replies 30 днів.

## Cron

Cron endpoint приймає тільки `POST` і потребує Bearer token:

```bash
curl -X POST \
  -H "Authorization: Bearer $CRON_SECRET" \
  https://<service-domain>/cron
```

Очікувані відповіді:

- `202 Accepted`: notification jobs надійно збережено в PostgreSQL і передано фоновим workers.
- `200 OK`: немає due subscribers або нових jobs для створення.
- `401 Unauthorized`: неправильний або відсутній token.
- `409 Conflict`: попередній cron run ще виконується.
- `429 Too Many Requests`: rate limit.
- `500 Internal Server Error`: помилка DB або оновлення cron state.

Один run створює до 500 jobs. Якщо due subscribers більше або частина пачок завершилася помилкою, решту
обробить наступний виклик. Стабільний backlog означає, що cron треба викликати частіше або бракує швидкості доставки.

## Цінові алерти

Міграція `010_add_price_alerts.sql` змінює значення інваріанта «одне активне notification job на чат»:
тепер він стосується лише `kind = 'scheduled'`; процентний алерт має не більше одного job за `price_alert_id`.
Старий binary не розрізняє типи повідомлень. Самого `DEFAULT 'scheduled'` недостатньо для безпечного rolling deployment.

Перший deployment:

1. Зробіть backup і перевірте міграцію на його тимчасовій копії.
2. Залиште `PRICE_ALERTS_ENABLED=false` та оновіть усі replicas на новий commit. Startup застосує міграцію 010.
3. Перевірте `/ready`, CI, звичайні `/subscribe`, `/interval`, `/unsubscribe` та планову доставку.
4. Лише коли старих replicas немає, задайте `PRICE_ALERTS_ENABLED=true` і виконайте redeploy тієї самої версії.
5. Перевірте `/alerts`, створення, список і скасування в окремому тестовому чаті. Не змінюйте production-ціни для smoke test.

Перевірка черги без розкриття chat IDs:

```sql
SELECT kind, status, COUNT(*) FROM notification_jobs GROUP BY kind, status ORDER BY kind, status;
SELECT status, COUNT(*) FROM price_alerts GROUP BY status ORDER BY status;
```

Прапорець `false` зупиняє лише створення й перевірку порогів: уже створені jobs продовжують доставлятися,
а список і скасування через `/alerts` працюють. Активні пороги не змінюються, але пропущені котирування не відтворюються.
При повторному ввімкненні перевіряється наступна свіжа котировка.

Час створення алерта, початку циклу спостереження та запису котирування береться з PostgreSQL.
Цикл, розпочатий до створення алерта, пропускає його навіть за затримки HTTP-відповіді чи запису в БД;
перевірка почнеться з наступного циклу. Межа свіжості також перевіряється за часом БД.
Якщо за ввімкнених алертів отримати час початку циклу не вдалося, нові ціни в цьому циклі не приймаються.
Уже збережені перетини обробляються незалежно від результату нового запиту Binance та feature flag.

Поки працює потік цін, рівні перевіряються за секундними свічками. Свічка не активує алерт, створений менш ніж за
секунду до її початку: запас покриває затримку мережі, а годинники Binance і сервера не порівнюються.

Поки одне повідомлення про алерти чату надсилається (`status = 'sending'`), інші алерти цього чату чекають: воно забирає їх
із собою. Після аварійного завершення процесу вони стають доступними, коли мине lease, тобто не пізніше ніж за 45 секунд.
`notification_jobs.telegram_message_id` показує, у якому повідомленні дійшов алерт, а `photo_file_id` — картку для кнопки
«Переслати другу».

Inline-режим вмикає власник у BotFather: `/setinline`, вибрати бота, написати підказку, наприклад `Картка алерта`.
Бот дізнається про це під час запуску, тому після ввімкнення перезапустіть його. Inline-запити обробляються без запису в БД.

Перед поверненням до binary, що не підтримує алерти: вимкніть прапорець на всіх replicas, дочекайтеся
завершення старих evaluator-ів, дайте новим workers обробити чергу або явно скасуйте алерти в меню.
Переконайтеся, що запит нижче повертає `0`, і лише тоді перемикайте код:

```sql
SELECT COUNT(*) FROM notification_jobs WHERE kind = 'price_alert' AND status IN ('pending', 'sending');
SELECT COUNT(*) FROM price_alert_crossings;
```

Для code rollback залишайте additive schema на місці. `goose down` для 010 навмисно відмовляється видаляти
схему, якщо є дані алертів; не обходьте цю перевірку і не видаляйте історію без окремого рішення та backup.
Звичайна історія notification jobs очищається за наявними retention-правилами; завершені price alerts
видаляються через 90 днів лише за відсутності пов'язаних jobs. Активні алерти автоматично не видаляються.

## Алерти З Точною Ціною На Кнопці

Міграція `013_allow_alert_levels_from_buttons.sql` замінює два обмеження `price_alerts`:

- активний алерт унікальний за `(chat_id, symbol, target_price)`, а не за відсотком;
- один Telegram update може створити кілька алертів із різними порогами (кнопка «Так, у будь-який бік»).

Нові обмеження м'якші за попередні, тому старий binary працює з новою schema: його `INSERT ... ON CONFLICT DO NOTHING`
не прив'язаний до конкретного індексу. Перед створенням індексу міграція скасовує лише активні дублікати з однаковою
ціною порога в тому самому чаті та залишає найстаріший. Перевірити їх кількість до deploy:

```sql
SELECT COUNT(*) FROM (
  SELECT 1 FROM price_alerts WHERE status = 'active'
  GROUP BY chat_id, symbol, target_price HAVING COUNT(*) > 1
) AS duplicates;
```

Порядок:

1. Зробіть backup.
2. Merge. Startup застосує міграцію 013; значення `PRICE_ALERTS_ENABLED` не змінюйте.
3. Перевірте `/ready`, `/start` і `/price`: ціни мають долари, гривню та зміну за 24 години.
   Відсоток з'являється після першої відповіді Binance `ticker/24hr`, зазвичай за кілька секунд після запуску.
4. Якщо алерти ще вимкнені, `/start` показує лише ціни. Коли всі replicas на новій версії, задайте
   `PRICE_ALERTS_ENABLED=true` і виконайте redeploy.
5. У тестовому чаті натисніть «Так, у будь-який бік», потім «Скасувати», і перевірте `/alerts`.

Кнопки з повідомлень попередньої версії (`alerts_add_…`, `alerts_menu`) продовжують працювати. Навпаки, старий binary
не розуміє нових кнопок і відповідає підказкою формату: під час rolling deploy або після rollback це очікувано.
Для code rollback залишайте schema на місці. `goose down` для 013 відмовиться працювати, якщо вже є пари алертів
з одного update або кілька активних алертів з однаковим відсотком.

Метрика `cryptopulse_binance_requests_total{status="day_open_error"}` рахує лише помилки добової зміни.
Вони прибирають відсоток із повідомлень, але не впливають на ціни та алерти.

## Зведення Раз На День

Міграція `015_add_daily_digest.sql` additive: `subscribers.digest_minute` (хвилина доби за Києвом, `NULL` — розсилка за
`interval_minutes`) і `notification_jobs.digest`. Зведення лишається `kind = 'scheduled'`, тому відписка, захист від дублів і
перенос групи працюють для нього так само. Для чатів зі зведенням `interval_minutes = 1440`.

Час настав, якщо від нього минуло не більше трьох годин (зокрема через північ) і `last_sent` раніший за нього. Порівнюються
покази годинника: коли восени година з 03:00 повторюється, зведення приходить один раз, а навесні 03:30 приходить о 04:00.
Хвилину доби рахує застосунок, а не PostgreSQL, тому версія tzdata в БД не важлива. `/cron` має викликатися щохвилини:
рідший виклик зсуває зведення.

Скільки чатів отримують зведення:

```sql
SELECT digest_minute, COUNT(*) FROM subscribers WHERE is_subscribed GROUP BY digest_minute ORDER BY digest_minute;
```

Rollback: попередній binary не читає `digest_minute` і надсилає таким чатам звичайне планове оновлення раз на 24 години.
Схему відкочувати не потрібно.

Перевірка після deploy: у тестовому чаті `/subscribe` показує картку й час, `/interval` дає змінити його, «Інший час»
показує 24 години, `/time 07:30` задає хвилини, «Вимкнути» і «Увімкнути знову» зберігають вибраний час.

## Налаштування Та Звичайний Текст

Міграція `016_add_quiet_nights.sql` additive: `subscribers.quiet_nights` і четверте значення `quiet_nights` у
`telegram_mutation_versions.setting`. Про звук застосунок вирішує під час відправлення: ніч триває з 23:00 до 07:00 за Києвом,
зведення раз на день тихе завжди. Якщо прочитати налаштування не вдалося, повідомлення надходить зі звуком.

Особисті повідомлення проходять той самий inbox, що й команди. Payload скорочується ще у webhook: без імені відправника, а текст
без монети чи ціни замінюється на `?`. Від монети, за якою бот не стежить, лишається тільки назва (`DOGE`), а від голосового,
фото чи стікера — порожній `voice` без ідентифікатора файлу. Скільки текстових прохань надійшло за добу:

```sql
SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE payload->'message'->>'text' = '?') AS unclear
FROM telegram_updates
WHERE payload->'message'->>'text' NOT LIKE '/%' AND created_at > NOW() - INTERVAL '1 day';
```

Rollback: попередній binary не відповідає на звичайний текст і надсилає нічні повідомлення зі звуком. Уже поставлені текстом
алерти для нього звичайні. Схему відкочувати не потрібно.

Перевірка після deploy: в особистому чаті `btc` показує рівні, `btc` із ціною ставить алерт, «Скасувати» його прибирає;
`/settings` змінює звук уночі й мову на місці; `/settings` і `/help` з'явилися в меню команд.

## Запрошення Та Джерела

Міграція `017_add_invites_and_sources.sql` additive: таблиці `chat_sources` (перша мітка, хто запросив, час першого алерта) і
`invite_links` (код особистого посилання). Наявні користувачі потрапляють у `chat_sources` з `source IS NULL`: вони не вважаються
новими, тому за чужим посиланням подарунка не отримують, а у звіті стоять окремим рядком.

Кількість місць не зберігається, а рахується з `chat_sources`: 10, плюс 5 за отримане запрошення, плюс 5 за кожного друга з
алертом, разом не більше 30. Рядки `chat_sources` не видаляються, бо інакше місця зникли б.

Звіт `/stats` доступний чату з `OWNER_CHAT_ID`. Те саме в SQL:

```sql
SELECT COALESCE(source, '(до обліку)') AS source, COUNT(*) AS opened, COUNT(first_alert_at) AS set_alert
FROM chat_sources GROUP BY source ORDER BY opened DESC;
```

Rollback: попередній binary знову обмежує всіх 10 місцями, але вже поставлені алерти працюють далі. Мітки `/start` він не записує.
Схему відкочувати не потрібно.

Перевірка після deploy: `/invite` показує картку й посилання, `/stats` відповідає лише власнику, меню команд однією мовою.

## Меню Команд

Default menu оновлюється під час startup мовами `uk`, `en` і `ru`. Меню окремого чату бот ставить одразу після вибору мови, а
застарілі меню перевіряє щохвилини, до 50 чатів за раз: так вони оновлюються після релізу або збою Telegram. Версія у
`subscribers.menu_version` складається з мови та хешу команд, тому зміна описів у коді не потребує ручних дій.

Скільки чатів ще чекають на меню, видно за різними версіями: `SELECT menu_version, COUNT(*) FROM subscribers GROUP BY 1;`.
Попередній binary колонку не читає; після rollback чати лишаються з останнім поставленим меню.

## Курс Гривні

Binance закрив пару USDT/UAH 28 вересня 2026 року, але API далі віддає її останню ціну, тому помилок у логах не було.
Відтоді джерело курсу — офіційний API НБУ:

```text
https://bank.gov.ua/NBUStatService/v1/statdirectory/exchange?json&valcode=USD&date=YYYYMMDD
```

Дата обов'язкова: без неї НБУ вдень уже віддає курс наступного робочого дня. Бот перевіряє, що у відповіді саме USD і
саме ця дата. Курс лежить у `market_prices` під символом `USDUAH`; старий рядок `USDTUAH` не використовується.

Якщо НБУ недоступний, у логах є `failed to fetch NBU hryvnia rate`, зростає `cryptopulse_nbu_requests_total{status="error"}`,
а запит повторюється щохвилини. Останній курс діє ще добу, потім ціни показуються лише в доларах. На алерти це не впливає.

## Картки З Ціною

Міграція `014_add_price_cards.sql` additive: `telegram_replies.card`, `telegram_replies.photo_message` і
`notification_jobs.card`. `message_text` завжди містить повний текст, тому старий binary під час rolling deploy
або після rollback надсилає ті самі екрани без картинок. Він не вміє змінювати підпис під фото, тому натискання
на кнопки вже надісланих карток не дасть видимої відповіді, доки працює старий код; команда `/start` допоможе.

Картка малюється в пам'яті перед надсиланням: приблизно 30–65 мс повного ядра CPU і до 30 МБ тимчасової пам'яті,
завжди по одній. На instance із часткою ядра час росте пропорційно, тому під час сплеску алертів стежте за backlog
у `notification_jobs`.

Історія для графіків надходить із Binance `klines` кожні 5 хвилин. Поки її немає (зазвичай кілька секунд після
запуску) або вона старша за 30 хвилин, екрани надходять текстом.

Перевірка після deploy: `/start` надсилає картку, кнопки «Інша монета» та «Мої алерти» змінюють її на місці.
У логах немає `price card is replaced with text`.

На картці «Мої алерти» до чотирьох алертів показано докладно, довший список стиснуто. Кнопка «✕» ставить алерту статус
`canceled`, а «Повернути» повертає той самий рядок `price_alerts` у `active` з новим `created_at` і видаляє його
`price_alert_crossings`. Після rollback старий binary не знає кнопки «Повернути» й відповідає підказкою формату.

Щоб швидко вимкнути картки, задайте `PRICE_CARDS_ENABLED=false` і виконайте redeploy: ціни, алерти й кнопки працюють далі.

- `cryptopulse_telegram_send_errors_total{type="card_fallback"}` — картку замінено текстом;
- `cryptopulse_binance_requests_total{status="history_error"}` — не вдалося оновити графік.

Шрифти Unbounded і Manrope поширюються за SIL Open Font License 1.1; тексти ліцензій лежать у `internal/cards/fonts`.

## Оновлення Durable Crossings І Версій Команд

Міграції 011 і 012 additive та застосовуються до початку serving. Перед deploy перевірте backup і upgrade
на його ізольованій копії. Не змінюйте вже застосовані migrations і не видаляйте version tables вручну.
Захист від запізнілих команд діє лише після заміни всіх старих replicas. Для переходу без змішаних workers
зупиніть старі instances перед запуском нової версії у запланованому вікні; Telegram повторить webhook,
що не отримав успішного HTTP response. Не видаляйте pending updates. Якщо обрано rolling deployment,
старі workers до завершення rollout усе ще мають попередню семантику.

`price_alert_crossings` зберігає перший зафіксований перетин кожного alert до атомарного trigger/enqueue.
Обробка порціями не видаляє залишок після timeout або зайнятого chat. Скасовані alerts не доставляються;
їхні crossings очищаються наступним циклом. Порожня таблиця означає відсутність цієї відкладеної роботи.

`telegram_mutation_versions` зберігає останню застосовану версію для subscription/interval/language/quiet_nights,
а `telegram_update_stream` визначає епоху після тижня без збережених updates. Для швидкості webhook
`last_received_at` оновлюється не частіше ніж раз на годину, тому його відставання до години є нормальним. Обидві таблиці входять до backup.
Не скидайте епоху чи версії для ручного replay; це може дозволити старій команді змінити нове налаштування.
Міграція 012 відновлює доступні версії з processed inbox rows під час upgrade.

```sql
SELECT COUNT(*), MIN(observed_at) FROM price_alert_crossings;
SELECT epoch, last_received_at FROM telegram_update_stream;
```

Для rollback збережіть additive schema. `goose down` відмовиться видалити непорожні crossings або
використані версії команд; попередня версія binary не забезпечує нові гарантії ordering/crossing recovery.
Помилка розбору `DATABASE_URL` навмисно не містить DSN: перевіряйте параметри в secret storage,
не публікуйте URL чи пароль у deployment logs або повідомленнях підтримки.

## Metrics

Metrics endpoint потребує Bearer token:

```bash
curl -H "Authorization: Bearer $METRICS_SECRET" \
  https://<service-domain>/metrics
```

`METRICS_SECRET` є обов'язковим і має відрізнятися від `CRON_SECRET`, щоб доступ до read-only metrics не надавав право запускати cron.

Корисні метрики:

- `cryptopulse_cron_runs_total`
- `cryptopulse_cron_claimed_subscribers_total`
- `cryptopulse_cron_deliveries_total`
- `cryptopulse_webhook_updates_total`
- `cryptopulse_telegram_send_errors_total`
- `cryptopulse_telegram_replies_total`
- `cryptopulse_binance_requests_total`
- `cryptopulse_price_stream_connections_total`
- `cryptopulse_nbu_requests_total`
- `cryptopulse_price_age_seconds`
- `cryptopulse_db_pool_connections`
- `cryptopulse_db_pool_wait_count`
- `cryptopulse_db_pool_wait_duration_seconds`

На що дивитися:

- зростання `telegram_send_errors_total`;
- часті `cron_runs_total{status="conflict"}`;
- `webhook_updates_total{status="persist_error"}`;
- backlog у `telegram_updates` зі статусами `pending` або `processing`;
- backlog у `telegram_replies` зі статусами `pending` або `sending`;
- `binance_requests_total{status!="success"}`;
- `price_stream_connections_total{status="failed"}`, якщо зростає довше кількох хвилин;
- `nbu_requests_total{status="error"}` довше за кілька годин;
- `price_age_seconds > 60`, що означає застарілі ринкові дані;
- зростання `db_pool_wait_count` або тривале `in_use == max_open`, що означає нестачу connection budget;
- DB errors у structured logs.

## Incident Playbooks

### `/ready` Fails

1. Перевірити Koyeb logs.
2. Перевірити `DATABASE_URL` у Koyeb environment variables.
3. На Hetzner перевірити PostgreSQL:

```bash
sudo systemctl status postgresql
sudo ss -tulpn | grep ':5432'
```

4. Перевірити firewall rules:

```bash
sudo iptables -L INPUT -n -v --line-numbers | grep 5432
sudo ip6tables -L INPUT -n -v --line-numbers | grep 5432
```

5. Якщо Koyeb egress IP змінився, оновити allow-rule.

### Cron Does Not Send Messages

1. Перевірити cron-job.org history.
2. Перевірити method: має бути `POST`.
3. Перевірити header:

```text
Authorization: Bearer <CRON_SECRET>
```

4. Перевірити `/metrics`:

```text
cryptopulse_cron_runs_total
cryptopulse_cron_deliveries_total
cryptopulse_telegram_send_errors_total
```

5. Перевірити subscribers:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT chat_id, interval_minutes, last_sent, is_subscribed, cron_claimed_until, delivery_suspended_until FROM subscribers ORDER BY last_sent ASC LIMIT 20;"
```

6. Перевірити outbox backlog і retention:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT status, COUNT(*) FROM notification_jobs GROUP BY status ORDER BY status;"
sudo -u postgres psql -d <database_name> -c "SELECT chat_id, COUNT(*) FROM notification_jobs WHERE status IN ('pending', 'sending') GROUP BY chat_id HAVING COUNT(*) > 1;"
```

7. Перевірити webhook inbox і reply outbox:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT status, COUNT(*) FROM telegram_updates GROUP BY status ORDER BY status;"
sudo -u postgres psql -d <database_name> -c "SELECT update_id, chat_id, status, attempts, claimed_until, next_attempt_at, last_error FROM telegram_updates WHERE status IN ('pending', 'processing', 'failed') ORDER BY update_id DESC LIMIT 20;"
sudo -u postgres psql -d <database_name> -c "SELECT chat_id, COUNT(*) FROM telegram_updates WHERE status IN ('pending', 'processing') GROUP BY chat_id HAVING COUNT(*) > 1 ORDER BY COUNT(*) DESC LIMIT 20;"
sudo -u postgres psql -d <database_name> -c "SELECT status, COUNT(*) FROM telegram_replies GROUP BY status ORDER BY status;"
sudo -u postgres psql -d <database_name> -c "SELECT id, source_update_id, chat_id, operation, status, attempts, next_attempt_at, last_error FROM telegram_replies WHERE status IN ('pending', 'sending', 'failed') ORDER BY id DESC LIMIT 20;"
```

### Telegram Webhook Does Not Work

1. Перевірити Koyeb logs на `unauthorized webhook`.
2. Перевірити `WEBHOOK_SECRET_TOKEN`.
3. Перевірити, що Telegram webhook URL вказує на:

```text
https://<service-domain>/webhook
```

4. Перевірити, що endpoint приймає тільки `POST`.
5. Перевірити durable inbox і reply outbox:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT status, COUNT(*) FROM telegram_updates GROUP BY status ORDER BY status;"
sudo -u postgres psql -d <database_name> -c "SELECT status, COUNT(*) FROM telegram_replies GROUP BY status ORDER BY status;"
```

### Binance Prices Are Stale

1. Перевірити logs на `price stream` і `binance`. `price stream is live` означає, що ціни надходять щосекунди;
   `price stream closed, reconnecting` раз на добу — норма: Binance закриває кожне з'єднання через 24 години.
   `price stream is unavailable` означає, що ціни запитуються раз на 15 секунд, доки бот пробує підключитися знову
   (з паузою до 30 секунд, по черзі до `stream.binance.com:9443` і `data-stream.binance.vision`).
2. Перевірити metrics:

```text
cryptopulse_price_stream_connections_total
cryptopulse_binance_requests_total
cryptopulse_price_age_seconds
```

   Під час роботи потоку `cryptopulse_binance_requests_total{status="success"}` не зростає: запити цін не потрібні.

3. Перевірити price cache у DB:

```bash
sudo -u postgres psql -d <database_name> -c "SELECT symbol, price, updated_at FROM market_prices ORDER BY symbol;"
```

### Suspected Public PostgreSQL Exposure

1. Перевірити з зовнішньої машини, чи доступний порт:

```bash
nc -vz <hetzner_server_ip> 5432
```

2. Якщо порт відкритий для всіх, негайно додати DROP rule для public traffic.
3. Перевірити PostgreSQL logs на brute-force attempts.
4. Змінити password для application user, якщо є підозра на витік.
5. Оновити `DATABASE_URL` у Koyeb і redeploy.

## Secret Rotation

Коли ротувати secrets:

- після підозри на витік;
- після випадкового показу token у logs/screenshots;
- після передачі доступу іншій людині;
- періодично для production hygiene.

Що ротувати:

- `TELEGRAM_APITOKEN`
- `WEBHOOK_SECRET_TOKEN`
- `CRON_SECRET`
- `METRICS_SECRET`
- PostgreSQL password у `DATABASE_URL`

Після rotation:

1. Оновити Koyeb environment variables.
2. Redeploy service.
3. Перевірити `/ready`.
4. Перевірити `/cron`.
5. Перевірити Telegram webhook.

## Rollback

Якщо новий deployment зламав застосунок:

1. У Koyeb відкотитися на попередній deployment/image.
2. Перевірити `/live` і `/ready`.
3. Перевірити logs.
4. Якщо була застосована destructive migration, відновити DB з backup.

Поточні migrations здебільшого additive/hardening, але backup перед їх запуском все одно обов'язковий.

## Production Readiness Notes

Поточний проєкт має хороший production baseline:

- Docker non-root runtime;
- pinned image digests;
- DB migration;
- authenticated cron/webhook/metrics;
- durable webhook inbox і cron outbox;
- per-chat Telegram update ordering через PostgreSQL claims/advisory locks;
- JSON structured logs;
- Prometheus metrics;
- graceful shutdown;
- CI checks;
- PostgreSQL integration tests;
- secret scanning.

Наступні покращення для більшого масштабу:

- static egress/private networking для Koyeb-to-PostgreSQL;
- automated backup schedule.
