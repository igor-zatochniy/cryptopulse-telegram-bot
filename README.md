# CryptoPulse Telegram Bot

[![CI](https://github.com/igor-zatochniy/cryptopulse-telegram-bot/actions/workflows/ci.yml/badge.svg)](https://github.com/igor-zatochniy/cryptopulse-telegram-bot/actions/workflows/ci.yml)
[![Telegram Bot](https://img.shields.io/badge/Telegram-Live%20Bot-2CA5E0?logo=telegram)](https://t.me/btc_eth_usdt_bot)

Production-орієнтований Telegram-сервіс на Go. Він відстежує ціни криптовалют, зберігає налаштування підписників у PostgreSQL, надсилає заплановані Telegram-сповіщення, має health/readiness endpoints і постачається як посилений Docker-образ.

Проєкт навмисно компактний, але побудований як реальний сервіс: міграції бази даних, graceful shutdown, CI-перевірки, Prometheus-метрики, rate limits, Docker hardening і явна обробка операційних помилок.

## Спробувати бота

Відкрийте CryptoPulse у Telegram:

[**Запустити @btc_eth_usdt_bot**](https://t.me/btc_eth_usdt_bot)

Після відкриття натисніть **Start** або надішліть команду:

```text
/start
```

## Demo

![CryptoPulse: картки з ціною BTC, підтвердженням алерта та спрацюванням на зростання й падіння](docs/images/price-cards.png)

![CryptoPulse: перший екран, вибір рівня та два алерти одним повідомленням](docs/images/bot-demo-start.png)

![CryptoPulse: алерт спрацював, три рівні в одному повідомленні та список алертів](docs/images/bot-demo-alerts.png)

## Основні команди

| Команда | Призначення |
| --- | --- |
| `/start` | Побачити ціни в доларах і гривні та поставити алерт на ±5% BTC одним натисканням |
| `/new` | Новий алерт: вибрати монету й рівень |
| `/subscribe` | Увімкнути зведення раз на день о 09:00 за Києвом і вибрати інший час |
| `/unsubscribe` | Вимкнути розсилку; цінові алерти працюють далі |
| `/price` | Курс зараз: той самий екран, що й `/start` |
| `/interval` | Змінити час зведення або отримувати курс частіше: від 1 хвилини до 24 годин |
| `/time 07:30` | Задати точний час зведення, а якщо розсилку вимкнено, то й увімкнути її; без аргументу відкриває те саме, що `/interval` |
| `/settings` | Налаштування одним екраном: зведення, звук уночі, мова |
| `/language` | Вибрати мову повідомлень |
| `/alerts` | Екран «Мої алерти»: скільки лишилося до кожного рівня, прибрати або повернути алерт, поставити новий (`/allerts` також підтримується) |
| `/invite` | Особисте посилання: другові й тобі по 5 додаткових місць для алертів |
| `/help` | Що можна написати боту |
| `/stats` | Лише для власника: з яких посилань приходять люди |

У меню Telegram стоять п'ять команд: `/new`, `/alerts`, `/price`, `/settings`, `/help`. Решта працює, але все те саме є в налаштуваннях.
В особистому чаті команди не обов'язкові: `btc 55000` або `ефір +5%` ставить алерт, `sol` показує курс і рівні.

### Зведення раз на день

Зведення надходить без звуку у вибраний час за Києвом: ціни в доларах і гривні, зміна за добу, алерти, що спрацювали
після попереднього зведення, та найближчий рівень. Нові чати починають зі зведення о 09:00; раніше вибраний інтервал не змінюється.
Час може бути будь-який: найзручніші години стоять на першому екрані, «Інший час» відкриває всі 24, а хвилини задає `/time 07:30`.
Якщо сервіс не працював у вибраний час, зведення прийде із запізненням до трьох годин, а пізніше — вже наступного дня.
Без свіжих цін зведення чекає наступного виклику `/cron`.
Курс за інтервалом приходить такою самою карткою, але зі звуком; якщо ціни застаріли, замість картки надходить текст із попередженням.
Після перших двох алертів чату бот сам пропонує надсилати ціни щоранку. Розсилка вмикається лише після згоди.

### Налаштування

`/settings` показує поточні значення просто на кнопках, а натискання змінює їх на місці. «Уночі: без звуку» робить тихими всі
повідомлення з 23:00 до 07:00 за Києвом: алерти приходять одразу, але без сигналу. Нові чати отримують повідомлення зі звуком.

### Запрошення та мітки посилань

`/invite` дає особисте посилання з випадковим кодом: Telegram ID у ньому немає. Новий користувач, який відкрив бота за таким
посиланням, одразу отримує 15 місць для алертів замість 10. Той, хто запросив, отримує ще 5, коли друг поставить перший алерт,
але не більше ніж 30 разом. Людина, яка вже відкривала бота, новою не вважається. У групах місць завжди 10.

Будь-яке посилання може мати мітку: `https://t.me/<bot>?start=<мітка>`, до 32 латинських літер, цифр, `_` або `-`.
Бот запам'ятовує лише мітку першого `/start`. Якщо мітка закінчується назвою монети, наприклад `site_eth`, відкриваються її рівні.
`/stats` показує для кожної мітки, скільки людей відкрили бота, поставили перший алерт і користуються ним зараз.
Звіт отримує лише чат із `OWNER_CHAT_ID`; для всіх інших команда не існує.

### Цінові алерти

За ввімкненої функції `/start` питає, чи написати, коли BTC зрушить на 5%: «Так, у будь-який бік», «Лише вгору» або «Лише вниз».
`/new`, «Інша монета» або `/alerts ETH` відкриває рівні ±5%, ±10%, ±20% для BTC, ETH, SOL або BNB.
`/alerts` показує «Мої алерти»: картку з пройденою частиною шляху до кожного рівня, від найближчого. Кнопка «✕» прибирає алерт,
а «Повернути» на тому самому екрані вмикає його знову з тим самим рівнем. Ціни, які пройшли повз прибраний алерт, його не запускають.
Кожне натискання змінює те саме повідомлення, а не надсилає нове. Якщо Telegram уже не дає редагувати повідомлення або немає
свіжої ціни для картки зі списком, бот надсилає нове.
Власний поріг: `/alerts BTC +7.5` або `/alerts ETH -12`. Підтримується до двох десяткових знаків:
зростання 0.01–1000%, падіння 0.01–99.99%. Пара котирування для всіх цих монет — USDT.
Точна ціна: `/alerts BTC 55000`.

В особистому чаті те саме можна написати звичайним текстом українською, російською або англійською:

| Повідомлення | Що зробить бот |
| --- | --- |
| `btc 55000`, `біток 55к`, `$BTC 55,000` | Алерт рівно на цю ціну; напрямок визначає поточний курс |
| `eth +5%`, `ефір впаде на 5%` | Алерт на відсоток від ціни зараз |
| `btc 2.3 млн грн` | Алерт на ціну в доларах, перераховану за курсом НБУ на цей момент |
| `55000` | Алерт на монету, ціна якої поруч із числом; якщо таких кілька, бот попросить назвати монету |
| `sol` | Курс і готові рівні |
| `btc 55000, eth 1800`, `btc і eth -5%`, `sol ±10%` | До п'яти алертів одразу; про рівень, який не вийшло поставити, бот скаже окремо |
| `курс`, `ціна` | Перший екран із цінами |
| `мої алерти` | Список алертів |
| `стоп`, `не пиши`, `/stop` | Вимикає розсилку, а якщо її немає, показує алерти, які можна прибрати |
| `doge 0.5`, `xrp` | Відповідь, що за цією монетою бот не стежить, і вибір із чотирьох наявних |

Число `70.000` бот читає як 70 або 70 000 — залежно від того, що ближче до курсу. Рівень, який відрізняється від ціни
більш ніж у 10 разів, він не ставить, а просить перевірити. На інший текст, невідому команду, голосове, фото чи стікер відповідає
підказкою, на альбом — одною. Переслані повідомлення алертів не створюють. Виправлене повідомлення бот читає як нове: щойно
новий рівень поставлено, рівень із попередньої редакції прибирається. У групах бот реагує лише на команди.

Якщо такий алерт уже стоїть, бот каже про це й не пропонує його скасувати: «Скасувати» прибирає лише щойно поставлене.

Кнопка передає ціну, яку показує, тому поріг алерта дорівнює числу на кнопці, навіть якщо ціна вже трохи змінилася.
Якщо ціна встигла пройти цей рівень, бот не створює алерт і пропонує нові. Команда з відсотком рахує поріг від поточної ціни:
база 60 000 USDT і +5% означають незмінний поріг 63 000 USDT. В обох випадках потрібна ціна зі свіжого кешу
(не старша за одну хвилину). Кожен алерт спрацьовує один раз; повідомлення про спрацювання показує ціну в доларах і гривні
та кнопки з наступними рівнями в обидва боки.

Рівні, які спрацювали з проміжком до 10 хвилин, приходять одним повідомленням: перше надходить одразу, а коли спрацьовує
наступний, бот надсилає спільну картку зі звуком і прибирає попередню. Якщо на попередній уже натиснули кнопку, вона лишається.
На одній картці до шести рівнів. Кнопка «За всіма, ще 5%» ставить наступний крок для кожної монети з картки.

«Переслати другу» відкриває вибір чату й підставляє туди картку алерта з кнопкою «Стежити за BTC теж»: друг отримує подарунок
за запрошенням і одразу бачить рівні цієї монети. Для цього в BotFather потрібен inline-режим (`/setinline`); без нього кнопка
пересилає текст із посиланням. Картку може переслати лише той, кому прийшов алерт.

Ціни надходять потоком Binance WebSocket `kline_1s`: щосекунди бот отримує найвищу й найнижчу ціну кожної монети
за цю секунду, тому помічає й коротке торкання рівня. Повідомлення надходить приблизно за 1–2 секунди після нього.
Поки потоку немає, ціни запитуються раз на 15 секунд, і коротке перетинання між запитами може залишитися непоміченим.
Перетини записуються в `price_alert_crossings` до обробки; якщо БД недоступна, свічки чекають на повтор до хвилини.
Зайнятий chat, межа batch або restart не скасовують цю роботу: наступний цикл обробляє збережений перетин,
навіть якщо нова ціна вже повернулася нижче/вище порога або Binance тимчасово недоступний.

Порядок створення алерта й спостереження ціни визначає годинник PostgreSQL, а не годинники replicas.
Алерт перевіряється лише за угодами й запитами, розпочатими після його створення: ціна, яка пройшла рівень раніше,
не може одразу активувати новий алерт. Кеш отримує час котирування за годинником БД.

Головна кнопка екрана синя (`style: primary`, Bot API 9.4); застосунки, які не знають кольорів, показують звичайну.

Перший екран, вибір рівня, підтвердження та спрацювання алерта бот надсилає неоновою карткою з графіком: за добу або,
для вибору рівня, за 30 днів. Картку малює сам застосунок (`internal/cards`) перед відправленням із даних, збережених у черзі.
Якщо історії цін ще немає, картку не вдалося намалювати або Telegram не приймає фото в цьому чаті, надходить
той самий екран текстом. `PRICE_CARDS_ENABLED=false` вимикає картки повністю.

Алерти незалежні від регулярної підписки: `/unsubscribe` вимикає лише розсилку.
На екрані `/alerts` можна прибрати активний алерт або його повідомлення, яке ще очікує доставки.
Повідомлення, вже прийняте Telegram, не відкликається. У групі алерти спільні для чату: учасники можуть ними керувати.
Ліміт — 10 активних алертів разом із повідомленнями, які очікують доставки, або до 30 із запрошеннями; саме їх показує `/alerts`.
Коли всі місця зайняті, бот пропонує замінити один із найдальших від ціни алертів. Старий алерт прибирається лише тоді, коли новий поставлено.
Однакова активна ціна порога для тієї самої монети не дублюється.

Створення алерта, reply outbox і завершення inbox атомарні. Спрацювання та створення notification job також атомарні.
Унікальний job на алерт не є гарантією exactly-once Telegram delivery: при неоднозначному мережевому результаті
залишається обмеження зовнішнього API. Якщо Telegram недоступний, доставка алерта повторюється до 24 годин від спрацювання:
пауза зростає до 10 хвилин, а коли відповідь втрачено й невідомо, чи повідомлення прийнято, — до 2 годин.
Статуси доставки видно у списку; job, що вичерпав це вікно, не створюється заново.
Завершені алерти зберігаються 90 днів і видаляються лише після очищення пов'язаних notification jobs.
Активні алерти зберігаються до спрацювання або скасування.
Результати доставки: `cryptopulse_price_alert_deliveries_total{status}`; лічильники cron залишаються лише для регулярної розсилки.

Функція за замовчуванням вимкнена: `PRICE_ALERTS_ENABLED=false`. Після оновлення всіх replicas її можна ввімкнути.
Бот оновлює default menu власними командами трьома мовами (`uk`, `en`, `ru`); команди, додані вручну, лишаються після них,
а прибрані з меню власні команди зникають.
Telegram вибирає мову default menu за мовою застосунку, тому чат із налаштуваннями отримує власне меню мовою, вибраною в боті.
Новій людині бот відповідає мовою її Telegram: українською, англійською або російською, для решти мов — українською.
Мова запам'ятовується з першого `/start`; змінити її можна в `/settings`.
Спеціальні chat scopes не змінюються; якщо вони налаштовані, додайте команди в них окремо.
Під час запуску бот так само оновлює тексти профілю: короткий опис і те, що видно в порожньому чаті до першого `/start`.
За англійської мови Telegram вони англійські, за будь-якої іншої, зокрема російської, — українські.
Вони лежать у `internal/telegram/profile.go`, тому зміни, зроблені в BotFather, наступний запуск замінить.
Аватар, картинку опису та назву бот не змінює.
Помилка синхронізації меню або профілю не зупиняє бота: команди та кнопки після `/start` продовжують працювати.
Порядок ввімкнення й відкату: [операційна інструкція](docs/operations.md#цінові-алерти).

## Deployment

- **Status:** Live
- **Platform:** Koyeb
- **Bot:** [@btc_eth_usdt_bot](https://t.me/btc_eth_usdt_bot)
- **Runtime:** Distroless Docker image, non-root
- **Health checks:** `/live` and `/ready`

## Можливості

- Telegram-команди для підписки, вибору мови, оновлення цін і часу розсилки.
- Тихе зведення раз на день у вибраний час за Києвом або курс за інтервалом.
- Заплановані сповіщення про ціни криптовалют через автентифікований endpoint `/cron`.
- Ціни щосекунди з Binance WebSocket; запасний шлях — звичайні запити раз на 15 секунд. Кеш пам'ятає час ціни, попереджає про застарілі дані та зберігається в PostgreSQL.
- Ціни в доларах зі зміною за 24 години та в гривні за офіційним курсом НБУ.
- Неонові PNG-картки з графіком ціни та рівнями алертів, намальовані на Go без зовнішніх сервісів.
- Стан підписників у PostgreSQL зі schema migration, defaults, constraints та indexes.
- Durable inbox для Telegram webhook updates з idempotency через `update_id`.
- Durable reply outbox для повторної доставки відповідей без повторного виконання команд.
- Повідомлення бота українською, англійською та російською мовами.
- JSON structured logs через `log/slog`.
- Prometheus-метрики за Bearer authentication.
- Liveness і readiness endpoints для production orchestration.
- Graceful shutdown для HTTP producers і worker pools.
- Посилений Docker runtime на базі distroless і non-root execution.

## Архітектура

```mermaid
flowchart LR
    Telegram["Telegram Webhook"] -->|POST /webhook| App["Go Bot Service"]
    Cron["cron-job.org / Scheduler"] -->|POST /cron + Bearer token| App
    Binance["Binance API"] -->|WebSocket, 1 s candles| App
    App -->|Fallback and history requests| Binance
    App -->|Inbox / Outbox / SQL queries| Postgres["PostgreSQL"]
    App -->|Send messages| TelegramAPI["Telegram Bot API"]
    App -->|GET /metrics + Bearer token| Metrics["Prometheus Metrics"]
    App -->|GET /live, /ready| Health["Health Checks"]
```

## Технологічний стек

- Go 1.26.12
- PostgreSQL
- Telegram Bot API
- Binance public WebSocket streams and REST API
- Prometheus client metrics
- Docker multi-stage build
- Distroless runtime image
- GitHub Actions CI
- Koyeb deployment

## Структура репозиторію

```text
.
├── .github/workflows/ci.yml      # CI: tests, vet, race, lint, govulncheck, Docker build, gitleaks
├── cmd/cryptopulse/main.go       # Тонка точка входу процесу
├── docs/operations.md            # Production runbook для деплою, DB, firewall і incident response
├── internal/app/                 # Бізнес-сценарії та lifecycle orchestration
├── internal/cards/               # Малювання карток із ціною: шрифти, графік, PNG
├── internal/config/              # Завантаження й перевірка environment variables
├── internal/httpserver/          # HTTP server, middleware та rate limiting
├── internal/metrics/             # Prometheus collectors
├── internal/storage/             # PostgreSQL connection pool
├── internal/telegram/            # Локалізація, клавіатури та Telegram error policy
├── internal/workers/             # Retry, lease і retention policy
├── migrations/*.sql             # Versioned Goose migrations для PostgreSQL
├── Dockerfile                    # Multi-stage production image
├── .golangci.yml                 # Конфігурація golangci-lint v2
├── .env.example                  # Безпечний шаблон environment variables
├── LICENSE                       # MIT license
├── .dockerignore
├── .gitignore
├── go.mod
└── go.sum
```

## Runtime Endpoints

| Endpoint | Метод | Auth | Призначення |
| --- | --- | --- | --- |
| `/live` | `GET` | none | Liveness check. Не звертається до зовнішніх залежностей. |
| `/ready` | `GET` | none | Readiness check. Перевіряє підключення до PostgreSQL. |
| `/webhook` | `POST` | `X-Telegram-Bot-Api-Secret-Token` | Зберігає команди, callbacks, особисті повідомлення боту й перетворення групи на супергрупу в durable inbox перед `200 OK`; повідомлення груп не зберігає. |
| `/cron` | `POST` | `Authorization: Bearer <CRON_SECRET>` | Створює durable notification jobs для due subscribers; доставку виконують фонові workers. |
| `/metrics` | `GET` | `Authorization: Bearer <METRICS_SECRET>` | Prometheus metrics. |

## Змінні Середовища

Скопіюйте приклад і заповніть реальні значення:

```bash
cp .env.example .env
```

Обов'язкові змінні:

| Variable | Обов'язкова | Опис |
| --- | --- | --- |
| `DATABASE_URL` | yes | PostgreSQL connection string. У production використовуйте щонайменше `sslmode=require`, а для перевірки сертифіката сервера — [`verify-full`](docs/operations.md#перевірка-сертифіката-postgresql). |
| `TELEGRAM_APITOKEN` | yes | Telegram bot token від BotFather. |
| `WEBHOOK_SECRET_TOKEN` | yes | Secret, який очікується від Telegram webhook requests. |
| `CRON_SECRET` | yes | Bearer secret для `/cron`. |
| `METRICS_SECRET` | yes | Окремий Bearer secret для `/metrics`; має відрізнятися від `CRON_SECRET`. |
| `PORT` | no | HTTP port. За замовчуванням `8080`. |
| `TELEGRAM_UPDATE_WORKERS` | no | Кількість inbox workers від `1` до `4`. За замовчуванням `4`; логічні 64 shards залишаються незмінним форматом даних. |
| `PRICE_ALERTS_ENABLED` | no | `false` за замовчуванням. `true` дозволяє створення й перевірку цінових алертів; збережені перетини та notification jobs обробляються незалежно від прапорця. |
| `PRICE_CARDS_ENABLED` | no | `true` за замовчуванням. `false` надсилає екрани алертів звичайним текстом без карток. |
| `TELEGRAM_POLLING` | no | `false` за замовчуванням. `true`: бот сам забирає повідомлення через `getUpdates` і веде розклад, webhook знімається під час старту. Публічна адреса й зовнішній cron не потрібні, але працювати має лише один екземпляр. |
| `OWNER_CHAT_ID` | no | ID особистого чату власника, якому доступний звіт `/stats`. Без нього звіт вимкнено. |
| `HEALTH_SIGNAL_URL` | no | Секретна адреса, яку бот щохвилини викликає, поки база відповідає, ціни свіжі, а Telegram віддає повідомлення. Коли виклики зникають, власнику пише Site Checker. Без неї сигнал вимкнено. |

Ніколи не комітьте реальні `.env` файли або production secrets.

## Міграції бази даних

Проєкт використовує `goose`. SQL-міграції вбудовуються в application binary через `embed.FS`. Під час startup новий instance:

```text
connect PostgreSQL
→ acquire migration advisory lock
→ apply pending migrations
→ verify required schema
→ start HTTP server and readiness
```

Advisory lock серіалізує migration step між replicas. Якщо migration або schema verification завершується помилкою, HTTP server не запускається і новий deployment не стає ready.

Перед merge зміни схеми в production-гілку потрібно зробити backup PostgreSQL. Міграції, які запускаються автоматично, мають бути backward-compatible за моделлю expand/migrate/contract: спочатку додається нова структура, потім оновлюється код і дані, а destructive cleanup виконується окремим контрольованим релізом.

Для ручної перевірки status або аварійного адміністрування встановіть Goose CLI:

```bash
go install github.com/pressly/goose/v3/cmd/goose@v3.25.0
goose -dir migrations postgres "$DATABASE_URL" status
goose -dir migrations postgres "$DATABASE_URL" up
```

Застосовані migration-файли не редагуються після деплою; кожна нова зміна схеми отримує наступний номер. Якщо production DB раніше вже отримала схему через старий ручний запуск SQL, startup migration зафіксує сумісний стан у таблиці версій `goose_db_version`. При конфлікті даних не форсуйте версію вручну: виправте дані або відновіть перевірений backup.

Поточний набір міграцій:

- `001_init_schema.sql` створює базові таблиці `subscribers` і `market_prices`, defaults, constraints та індекси.
- `002_add_notification_outbox.sql` додає durable outbox для cron delivery.
- `003_add_delivery_cooldown.sql` додає cooldown після exhausted transient delivery failures.
- `004_add_outbox_retention.sql` додає retention indexes для очищення старих outbox jobs.
- `005_add_telegram_update_inbox.sql` додає durable inbox для Telegram webhook updates.
- `006_add_job_claim_token.sql` додає ownership token і unique active-job invariant для notification workers.
- `007_add_telegram_reply_outbox.sql` додає durable outbox для інтерактивних Telegram send/edit відповідей.
- `008_add_notification_job_cancellation.sql` додає terminal-статус `canceled` для сповіщень, скасованих після відписки.
- `009_harden_market_price_constraint.sql` видаляє некоректні legacy-ціни та вимагає додатне скінченне значення для кожної нової ціни.
- `010_add_price_alerts.sql` додає одноразові цінові алерти та розділяє інваріанти scheduled/price-alert notification jobs.
- `011_add_price_alert_crossings.sql` зберігає виявлені перетини до створення notification jobs.
- `012_add_telegram_mutation_versions.sql` додає версії налаштувань і епохи Telegram update IDs.
- `013_allow_alert_levels_from_buttons.sql` робить активний алерт унікальним за ціною порога, а не за відсотком, і дозволяє створити два алерти одним натисканням.
- `014_add_price_cards.sql` додає до черг дані карток; повний текст повідомлення зберігається поруч як запасний варіант.
- `015_add_daily_digest.sql` додає час зведення для чату та позначку зведення в черзі сповіщень.
- `016_add_quiet_nights.sql` додає для чату вибір «уночі без звуку».
- `017_add_invites_and_sources.sql` додає коди запрошень і мітку, за якою людина вперше відкрила бота.
- `018_add_chat_menu_version.sql` запам'ятовує, яке меню команд уже отримав чат.
- `019_add_sent_alert_message.sql` запам'ятовує повідомлення й картку, з якими алерт дійшов до чату.

## Локальна розробка

Встановіть Go 1.26.12 або дозвольте Go toolchain directive завантажити потрібну версію автоматично.

```bash
go mod download
go test ./...
go run ./cmd/cryptopulse
```

Під час локальної розробки застосунок автоматично завантажує `.env`.

## Docker

Зберіть production image:

```bash
docker build -t cryptopulse-telegram-bot .
```

Запустіть його:

```bash
docker run --rm -p 8080:8080 --env-file .env cryptopulse-telegram-bot
```

Фінальний образ використовує:

- pinned base image digests
- static Go binary
- distroless runtime
- `nonroot:nonroot`
- Docker healthcheck через `/live`

## CI/CD

GitHub Actions запускається на кожен push і pull request:

- `go test ./...`
- `go vet ./...`
- `go test -race ./...`
- `go test -tags=integration ./...`
- застосування `goose` migrations до чистого PostgreSQL
- `govulncheck`
- `golangci-lint v2.12.0`
- Docker build
- gitleaks secret scan

Поточний CI status показаний badge у верхній частині README.

Integration tests у CI використовують PostgreSQL service через `INTEGRATION_DATABASE_URL`. Локально, якщо ця змінна не задана, тести використовують `testcontainers-go` і потребують доступного Docker daemon.

## Операції

Докладний production runbook: [docs/operations.md](docs/operations.md).

Readiness check:

```bash
curl -fsS https://<service-domain>/ready
```

Приклад cron trigger:

```bash
curl -X POST \
  -H "Authorization: Bearer $CRON_SECRET" \
  https://<service-domain>/cron
```

Приклад metrics request:

```bash
curl -H "Authorization: Bearer $METRICS_SECRET" \
  https://<service-domain>/metrics
```

Очікувана поведінка в production:

- `/live` залишається lightweight для liveness checks.
- `/ready` повертає помилку, якщо PostgreSQL недоступний.
- `/cron` відхиляє unauthorized calls і overlapping runs через PostgreSQL advisory lock.
- Один виклик `/cron` створює до 500 notification jobs (5 пачок по 100); решта due subscribers чекає наступного виклику.
- Permanent Telegram delivery errors відписують недоступних користувачів.
- Transient Telegram errors не оновлюють `last_sent`, щоб дозволити наступну спробу.
- Бот показує час останнього успішного отримання ціни та позначає дані старші за одну хвилину як застарілі.
- Зміна за 24 години оновлюється раз на хвилину окремим запитом Binance. Якщо її немає або вона старша за 10 хвилин, бот показує ціну без відсотка.
- Гривня рахується за офіційним курсом долара НБУ на поточну дату за Києвом. Він оновлюється кожні 15 хвилин і одразу після півночі, зберігається в PostgreSQL і зникає з повідомлень, якщо НБУ недоступний понад добу. Це не біржовий курс USDT: пари USDT/UAH на Binance більше немає.

## Нотатки З Безпеки

- Secrets читаються тільки з environment variables.
- Telegram webhook requests потребують `WEBHOOK_SECRET_TOKEN`.
- Cron і metrics endpoints потребують різних Bearer secrets.
- Тіло webhook request має обмеження за розміром.
- Webhook повертає `200 OK` на команду, особисте повідомлення або callback тільки після збереження update у PostgreSQL. Від особистого повідомлення зберігаються лише ID чату й повідомлення, час і текст, у якому є монета або ціна; будь-який інший текст та ім'я відправника не зберігаються. Текст повідомлень у групах не зберігається зовсім.
- HTTP methods явно перевіряються.
- Cron має глобальний rate limit. Webhook limiter використовує видимий `RemoteAddr`; за reverse proxy це може бути спільний proxy-level budget.
- PostgreSQL не має бути відкритим у public internet. У production обмежуйте `5432/tcp` trusted egress IPs, private networking або VPN.
- Docker runtime не запускається від root.

## Нотатки З Надійності

- Вибір cron subscribers використовує короткі database claims із `FOR UPDATE SKIP LOCKED`.
- Cron jobs створюються як durable rows у PostgreSQL outbox.
- Telegram webhook updates створюються як durable rows у PostgreSQL inbox.
- Інтерактивні відповіді фіксуються в PostgreSQL reply outbox до переходу update у `processed`.
- Command mutation, reply outbox rows і перехід inbox update у `processed` фіксуються однією PostgreSQL-транзакцією.
- Transient Telegram error повторює лише reply job і не виконує state-changing команду повторно.
- Duplicate webhook delivery не створює повторну роботу завдяки унікальному `update_id`.
- Notification workers отримують `claim_token`; stale worker не може завершити job після повторного claim іншим worker.
- Завершення inbox/outbox job перевіряє поточний claim state, тому stale worker не може перезаписати результат свіжого claim.
- Уже збережені updates одного chat обробляються послідовно між replicas через SQL claim rule і PostgreSQL advisory lock.
- Підписка, інтервал і мова мають окремі версії: запізніла стара команда не перезаписує новіше налаштування. Вона завершується без повторної mutation і без застарілого підтвердження; callback отримує порожній ACK.
- Після семи днів без збережених updates починається нова епоха IDs, тому нові менші Telegram IDs не блокуються старими версіями. Версії попередньої епохи залишаються в БД.
- Вибір інтервалу або часу зведення не вмикає підписку; передумови перевіряються під час обробки. Відхилений вибір не повторюється автоматично після пізнішого надходження `/subscribe`. Старий callback не змінює інтервал або час новішої підписки.
- Мова користувача читається з PostgreSQL під час обробки update, без локального per-replica cache.
- Telegram sends виконуються поза database transactions.
- Telegram delivery використовує at-least-once semantics. Після підтвердженого send DB-finalization повторюється до п'яти разів із bounded backoff без повторного Telegram request у межах тієї самої processing attempt. Рідкісний duplicate залишається можливим, якщо process завершується після прийняття message Telegram, але до durable збереження status `sent`.
- Успішні sends оновлюють `last_sent`; невдалі sends не оновлюють.
- `/unsubscribe` атомарно вимикає підписку та скасовує активний scheduled job; notification worker повторно перевіряє підписку під per-chat advisory lock.
- Transient retry очищає subscriber claim, але pending outbox job не дозволяє створити другу active job для того самого chat.
- Після вичерпання transient retry attempts планового сповіщення підписник тимчасово призупиняється через `delivery_suspended_until`. Цінові алерти повторюються до 24 годин і забираються workers раніше за планові сповіщення.
- Відповідь, яку Telegram відхилив із кодом 400, не повторюється й не затримує наступні відповіді того самого chat.
- Після перетворення групи на супергрупу підписка, алерти й недоставлені повідомлення переносяться на новий chat ID: за service message або за відповіддю Telegram на send. Наявні налаштування супергрупи не перезаписуються старішими.
- Outbox retention видаляє `sent` і `canceled` jobs після 30 днів, а `failed` jobs після 90 днів; `pending` і `sending` jobs не видаляються.
- Inbox retention видаляє `processed` updates після 7 днів, а `failed` updates після 30 днів; `pending` і `processing` updates не видаляються.
- Reply outbox retention видаляє `sent` replies після 7 днів, а `failed` replies після 30 днів.
- `shard_id` обчислюється за постійними 64 логічними shards; змінна кількість workers детерміновано розподіляє між собою всі shards.
- Query operations і session-level advisory locks використовують окремі PostgreSQL pools із сумарним лімітом 28 connections на replica.
- Lock budget покриває 4 update workers, 3 notification workers, 3 reply workers, 1 cron advisory lock і 1 operational reserve; перевищення worker limit відхиляється під час завантаження config.
- HTTP server, price ticker, retention cleaner та всі worker pools відстежуються спільним `WaitGroup`.
- Єдиний 30-секундний shutdown budget охоплює HTTP shutdown, producer drain і worker drain; DB закривається тільки після завершення tracked goroutines.
- Незавершені inbox/outbox rows повторно підхоплюються після lease timeout.

## Ключові Інженерні Рішення

У проєкті реалізовано:

- production-oriented Go service design у компактному коді
- PostgreSQL schema hardening і migration discipline
- container hardening із distroless і non-root runtime
- CI pipeline з tests, race detector, linting, vulnerability scanning, Docker build і secret scanning
- PostgreSQL integration tests через testcontainers-go
- реальну operational security роботу, включно із protected metrics, authenticated cron і restricted database exposure

## Ліцензія

Проєкт поширюється за ліцензією MIT. Дивіться [LICENSE](LICENSE).
