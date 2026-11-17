# AI Telegram Bot

MVP Telegram-бота на Go + Postgres:

- универсальные AI-ответы на пользовательский запрос;
- рерайт, перевод, улучшение и генерация текста через обычное сообщение;
- 10 бесплатных запросов в день;
- Premium на 30 дней без лимита;
- Telegram Stars, Pally, Heleket и CryptoBot как платежные каналы.

## Быстрый Старт

```bash
cp .env.example .env
docker compose up -d postgres
go run ./cmd/bot
```

Перед запуском заполните минимум:

- `TELEGRAM_BOT_TOKEN`
- `DATABASE_URL`
- `AI_PROVIDER`
- API-ключ выбранного AI-провайдера: `GEMINI_API_KEY`, `GROQ_API_KEY`, `MISTRAL_API_KEY`, `OPENROUTER_API_KEY` или `DEEPSEEK_API_KEY`

Схема создается автоматически при старте. SQL также лежит в `migrations/001_init.sql`.

В Docker Compose Postgres проверяется через `pg_isready`, а бот дополнительно сам ретраит подключение к БД. Настройки: `DB_CONNECT_ATTEMPTS` и `DB_CONNECT_DELAY_SECONDS`.

Postgres в compose привязан к `127.0.0.1:5432`, чтобы его не сканировали снаружи. Для продакшена лучше держать порт закрытым фаерволом или убрать публикацию порта полностью.

## Пользовательский Интерфейс

Основной UX сделан через inline-кнопки, прикрепленные к сообщениям:

- пользователь просто пишет запрос обычным сообщением;
- бот учитывает последние сообщения диалога: `FREE_CONTEXT_MESSAGES=5` для free и `PREMIUM_CONTEXT_MESSAGES=20` для Premium;
- `💎 Подписка` — создает доступные счета.
- `Проверить оплату` — показывает текущий статус последнего платежа.
- `🎁 Пробный период` — выдает trial на `TRIAL_DAYS`, если пользователь еще не использовал его.
- `ℹ️ Инфо` — правила сервиса, политика конфиденциальности, оферта и поддержка.

Команды оставлены только как запасной вход: `/start` и скрытая `/admin` для администраторов.

После обновления со старой версии `/start` убирает нижнюю Reply Keyboard и показывает новое inline-меню.

## AI Провайдеры

`AI_PROVIDER` поддерживает:

- `gemini`
- `groq`
- `mistral`
- `openrouter`
- `deepseek`

Gemini REST вызывается через `v1beta/models/<model>:generateContent` с заголовком `x-goog-api-key`. По умолчанию используется `GEMINI_MODEL=gemini-flash-latest` и `GEMINI_THINKING_BUDGET=0`. Для явно запиненных Gemini 3.x можно поставить `GEMINI_THINKING_LEVEL=low` или `minimal`.

DeepSeek вызывается через OpenAI-compatible `https://api.deepseek.com/chat/completions`. По умолчанию используется `deepseek-v4-flash` с `thinking: disabled`, чтобы рерайт и перевод были дешевле и быстрее.

Groq вызывается через OpenAI-compatible `https://api.groq.com/openai/v1/chat/completions`. По умолчанию: `GROQ_MODEL=llama-3.1-8b-instant`.

Mistral вызывается через `https://api.mistral.ai/v1/chat/completions`. По умолчанию: `MISTRAL_MODEL=mistral-small-latest`.

OpenRouter вызывается через `https://openrouter.ai/api/v1/chat/completions`. По умолчанию: `OPENROUTER_MODEL=openrouter/free`. Можно указать конкретную модель из каталога OpenRouter. Для атрибуции приложения есть необязательные `OPENROUTER_HTTP_REFERER` и `OPENROUTER_TITLE`.

При HTTP 429 от Mistral, Groq или OpenRouter бот делает до двух повторов: учитывает `Retry-After` (секунды или HTTP-дата), а без корректного заголовка ждёт около 1 и 2 секунд с небольшой случайной добавкой. Все попытки и ожидания укладываются в общий `REQUEST_TIMEOUT_SECONDS` (по умолчанию 45 секунд). Остальные ошибки автоматически не повторяются. Если 429 сохраняется, проверьте квоты и ограничения в кабинете провайдера: повторы не увеличивают доступный лимит.

Быстрое переключение:

```env
AI_PROVIDER=groq
GROQ_API_KEY=...
```

## Webhook URL

Для внешних провайдеров нужен публичный `PUBLIC_BASE_URL`. Чтобы бот не конфликтовал с другими проектами на том же домене, callback-и вынесены под `WEBHOOK_BASE_PATH`, по умолчанию `/ai-bot`.

- Pally: `https://your-domain/ai-bot/webhooks/pally`
- Heleket: `https://your-domain/ai-bot/webhooks/heleket`
- CryptoBot: `https://your-domain/ai-bot/webhooks/cryptobot/<CRYPTO_PAY_WEBHOOK_SECRET>`

CryptoBot webhook нужно указать в настройках приложения Crypto Pay. Для Heleket `url_callback` передается при создании счета. Pally postback URL обычно задается в настройках магазина.

## Админ-Панель

Доступ выдается через `ADMIN_IDS`, например:

```env
ADMIN_IDS=123456789,987654321
```

В админке есть:

- статистика пользователей, запросов и платежей;
- поиск пользователей по Telegram ID, username или имени;
- ручная выдача Premium пользователю;
- pending-платежи и ручное подтверждение/отклонение оплаты;
- включение и отключение Stars, Pally, Heleket, CryptoBot без перезапуска;
- создание и восстановление JSON-бэкапов основных таблиц;
- тест уведомлений.

## Уведомления В Группу

Укажите `NOTIFY_CHAT_ID` и ID топиков:

```env
NOTIFY_CHAT_ID=-1001234567890
NOTIFY_TOPIC_USERS=11
NOTIFY_TOPIC_PAYMENTS=12
NOTIFY_TOPIC_ADMIN=13
NOTIFY_TOPIC_BACKUPS=14
NOTIFY_TOPIC_ERRORS=15
```

Если topic ID оставить `0`, сообщение уйдет в общий топик. Бот должен быть добавлен в группу и иметь право писать сообщения.

## Nginx

Пример reverse proxy для host nginx лежит в `deploy/nginx/ai-bot.conf`. Он прокидывает только `/ai-bot/` в приложение, оставляя остальные path-prefix-ы свободными для других проектов.

Для локального запуска через Docker:

```bash
cp .env.example .env
docker compose up --build
```

По умолчанию nginx будет доступен на `http://localhost:8088/ai-bot/healthz`. Порт можно поменять через `NGINX_HTTP_PORT`.

## База

Основная таблица называется `sqlusers`, как в ТЗ:

- `telegram_id`
- `requests_today`
- `is_premium`

Для корректного дневного лимита, trial и подписки добавлены поля `request_day`, `total_requests`, `trial_used`, `trial_until`, `premium_until`. Платежи хранятся в `payments`, настройки платежек в `provider_settings`, бэкапы в `backups`.

Бэкапы в админке являются прикладными JSON-снимками таблиц `sqlusers`, `conversation_messages`, `payments`, `provider_settings`, `app_settings`. Для полного аварийного восстановления сервера дополнительно используйте обычный `pg_dump`.

История диалогов хранится в `conversation_messages`. Бот читает только последние сообщения по лимитам `FREE_CONTEXT_MESSAGES` и `PREMIUM_CONTEXT_MESSAGES`, а длинные старые сообщения обрезаются в prompt до `CONTEXT_MESSAGE_MAX_CHARS`.

## Важное Про Stars

Для цифровых товаров и услуг внутри Telegram актуальные правила Telegram требуют Telegram Stars (`XTR`). Pally, Heleket и CryptoBot оставлены как внешние платежные адаптеры, но их использование в конкретном сценарии стоит сверить с правилами Telegram, App Store и Google Play.
