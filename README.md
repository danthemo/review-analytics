# Reviews Platform

Высокопроизводительная платформа для сбора отзывов о товарах с маркетплейсов, анализа тональности отзывов с помощью моделей машинного обучения и расчета итогового байесовского рейтинга товаров.

Проект декомпозирован на **высоконагруженный Go-бэкенд (Go 1.26.5)** и **изолированные Python-микросервисы (Python 3.10)**, взаимодействующие через брокер сообщений **RabbitMQ**.

---

## Что делает проект

1. **Создание карточки товара** (Wildberries, Ozon, Яндекс Маркет или общий поиск).
2. **Сбор отзывов** (Python-скрапер на Playwright для Wildberries, Ozon и Яндекс Маркета + нативный Go-коллектор в качестве быстрого fallback-адаптера).
3. **Нормализация и дедупликация** отзывов по уникальному ключу `sha256(product_id + ext_id / text_hash)`.
4. **Сохранение в PostgreSQL 16** (Go-бэкенд является единственным владельцем базы данных).
5. **Анализ тональности отзывов** (изолированный ML-микросервис на Python 3.10 с поддержкой PyTorch / Transformers / RuBERT и встроенным прозрачным fallback-анализатором).
6. **Расчет итогового сглаженного рейтинга** по байесовской формуле.
7. **Визуализация аналитики** через веб-интерфейс (React/Vite).

---

## Архитектура системы

```mermaid
flowchart TD
    Client(["Клиенты / Web / Frontend"]) -->|HTTP REST / JSON :8000| GoBackend["Go Backend (Go 1.26.5)<br>HTTP REST API, Auth, Validation, DB Master, Orchestrator"]

    subgraph Storage ["Инфраструктура Данных"]
        DB[("PostgreSQL 16")]
        Broker{{"Message Broker<br>(RabbitMQ 3.13)"}}
    end

    GoBackend <-->|SQL / Transactions| DB
    GoBackend -->|Publish tasks.ml| Broker
    GoBackend -->|Publish tasks.parser| Broker
    Broker -->|RPC Reply results| GoBackend

    subgraph PythonWorkers ["Python 3.10 Микросервисы (No DB, No Web Frameworks)"]
        Parser["python-parser (Playwright Worker)<br>Сбор Wildberries / Ozon / Yandex Market"]
        ML["python-ml (NLP Sentiment Worker)<br>Инференс PyTorch / Transformers"]
    end

    Broker -->|tasks.parser| Parser
    Broker -->|tasks.ml| ML
```

### Компоненты системы

- **`go-backend` (Go 1.26.5):**
  - Единая точка входа API и ядро бизнес-логики.
  - Управление жизненным циклом товаров, отзывов и рейтингов.
  - Единственный сервис, подключенный к PostgreSQL (выполняет миграции и CRUD).
  - Оркестрация асинхронных задач через RabbitMQ.
  - Встроенный нативный адаптер для сбора отзывов с Wildberries (используется как быстрый fallback).
- **`python-ml` (Python 3.10):**
  - Изолированный контейнер для инференса модели анализа тональности (`tasks.ml`).
  - Полная очистка от legacy: отсутствие FastAPI, Uvicorn, SQLAlchemy, Alembic.
  - Поддержка нейросетевых весов RuBERT / RoBERTa с прозрачным русскоязычным правилом-анализатором для тестов при отсутствии скачанных чекпоинтов.
- **`python-parser` (Python 3.10 + Playwright):**
  - Изолированный скрапинг-воркер для Wildberries, Ozon и Яндекс Маркета (`tasks.parser`).
  - Понятные диагностические логи при блокировках или капчах маркетплейсов.
- **`frontend-service` (React + Vite):**
  - Карточки товаров, распределение тональности, сравнение маркетплейсов, таблица отзывов.
- **`postgres` (PostgreSQL 16):**
  - Централизованное хранилище данных: таблицы `products`, `reviews`, `review_analysis`, `ratings`.
- **`rabbitmq` (RabbitMQ 3.13):**
  - Брокер сообщений для надежного асинхронного межсервисного взаимодействия с поддержкой подтверждений доставки (ACK/NACK).

---

## Формула расчета байесовского рейтинга

Расчет рейтинга товара выполняется в `go-backend/internal/service/rating_calculator.go`:

$$P = \text{положительные отзывы}, \quad N = \text{нейтральные}, \quad G = \text{отрицательные}, \quad T = P + N + G$$

$$\text{sentiment\_score} = \frac{P + 0.5 \cdot N}{T}$$

$$\text{bayesian\_score} = \frac{T}{T + m} \cdot \text{sentiment\_score} + \frac{m}{T + m} \cdot C$$

$$\text{final\_rating} = 1 + 4 \cdot \text{bayesian\_score}$$

Параметры по умолчанию: $m = 20$, $C = 0.5$. Байесовское сглаживание предотвращает искусственные экстремальные оценки при малом количестве отзывов.

---

## Запуск проекта

### 1. Подготовка конфигурации

```bash
cp .env.example .env
```

### 2. Запуск всех контейнеров через Docker Compose

```bash
docker compose up --build
```

После старта доступны следующие сервисы:

- **Frontend UI:** `http://localhost:5173`
- **Go Backend API:** `http://localhost:8000`
- **noVNC Live Browser Screen (Live-просмотр работы парсеров / ручное решение капчи):** `http://localhost:6080/vnc.html`
- **RabbitMQ Dashboard:** `http://localhost:15672` (логин: `guest`, пароль: `guest`)
- **PostgreSQL:** `localhost:5432`

---

## API Спецификация

### Основные эндпоинты Go Backend (`:8000`)

| Метод | Путь | Описание |
| :--- | :--- | :--- |
| `GET` | `/health` | Проверка здоровья бэкенда и версии Go |
| `POST` | `/products` | Создать товар в каталоге |
| `GET` | `/products` | Получить список всех товаров |
| `GET` | `/products/{id}` | Получить товар по идентификатору |
| `DELETE` | `/products/{id}` | Удалить товар (каскадно с отзывами и рейтингом) |
| `POST` | `/products/{id}/collect` | Запустить сбор отзывов с маркетплейсов |
| `POST` | `/products/{id}/analyze` | Запустить анализ тональности отзывов |
| `POST` | `/products/{id}/rating` | Пересчитать байесовский рейтинг товара |
| `GET` | `/products/{id}/summary` | Получить сводку: товар, отзывы, тональность, рейтинг |

### Frontend-ориентированные эндпоинты (`/api/*`)

| Метод | Путь | Описание |
| :--- | :--- | :--- |
| `GET` | `/api/products` | Список карточек товаров со статусами |
| `POST` | `/api/products/analyze` | Полный цикл: создание $\to$ сбор $\to$ анализ $\to$ рейтинг |
| `GET` | `/api/products/{id}` | Карточка товара |
| `POST` | `/api/products/{id}/refresh` | Пересбор и обновление статистики товара |
| `DELETE` | `/api/products/{id}` | Удалить товар |
| `GET` | `/api/products/{id}/reviews` | Таблица отзывов товара с тональностями |
| `GET` | `/api/products/{id}/stats` | Подробная статистика для графиков (проценты, площадки) |

---

## Логирование и диагностика

Система снабжена понятным структурированным логированием:
- **`go-backend`:** Логгер `log/slog` с атрибутами `product_id`, `task_id`, `version`.
- **`python-ml`:** Логирует статус инициализации весов модели. При отсутствии весов в `/app/artifacts/model` явно сообщает о переключении на fallback-анализатор.
- **`python-parser`:** Логирует каждый шаг браузера. При возникновении капчи или блокировки маркетплейса логирует причину и мягко передает управление дальше, не блокируя работу основного бэкенда.

---

## Запуск тестов

### Тесты Go Backend:
```bash
cd go-backend
go test -v ./...
```

### Тесты Python-микросервисов:
```bash
# Тест ML сервиса
python python-ml/src/main.py --test

# Тест Parser сервиса
python python-parser/src/main.py --test
```
