# Архитектура TableOrder

```mermaid
flowchart LR
    Guest["Гость, повар, администратор"] --> Web["Next.js и BFF"]
    Guest -->|WebSocket| Gateway
    Web -->|REST| Gateway["Go API Gateway"]
    Gateway --> Identity
    Gateway --> Menu
    Gateway --> Booking
    Gateway --> Order
    Gateway --> Payment
    Gateway --> Kitchen
    Gateway --> Notification
    Gateway --> Loyalty
    Gateway --> Analytics
    Order -->|gRPC| Menu
    Order -->|gRPC| Booking
    Payment -->|REST| Order
    Booking --> Bus["Kafka"]
    Order <--> Bus
    Payment <--> Bus
    Kitchen <--> Bus
    Bus --> Notification
    Bus --> Loyalty
    Bus --> Analytics
```

У каждого из девяти сервисов своя база PostgreSQL и пользователь. Для учебного масштаба состояние агрегатов хранится в JSONB внутри базы владельца. Booking дополнительно поддерживает таблицу слотов с уникальным составным ключом. Обновление состояния, проверка слота и запись outbox происходят в одной транзакции. Между базами передаются UUID. Redis не выдаёт решения о брони и оплате, он обслуживает каталог и корзину.

## Сценарий заказа

1. Booking записывает бронь и `reservation.created`. Order подтверждает через gRPC, что бронь принадлежит гостю, и получает из Menu снимки цен и доступности.
2. Payment получает сумму из Order. Тестовый провайдер доставляет результат через HMAC webhook. Клиент может инициировать новую попытку после отказа. Повторный результат для одной попытки не включает кухню повторно.
3. После `payment.succeeded` Order сохраняет переходы `paid` и `confirmed`. Kitchen получает `order.confirmed`, создаёт тикет и актуализирует очередь по действиям повара.
4. При `order.ready` гость получает обновление по WebSocket. Администратор отмечает выдачу и закрытие. `order.completed` формирует бонусы и обновляет отчётность.
5. Если заказ отменён до начала приготовления, Payment отменяет ожидающую попытку или формирует возврат, а Kitchen снимает тикет с очереди.

## Доставка событий

| Топик | Ключ | События |
| --- | --- | --- |
| `reservations.events` | ID брони | `reservation.created`, `reservation.updated`, `reservation.cancelled` |
| `orders.events` | ID заказа | `order.created`, `order.paid`, `order.confirmed`, `order.cooking`, `order.ready`, `order.served`, `order.completed`, `order.cancelled` |
| `payments.events` | ID заказа | `payment.succeeded`, `payment.failed`, `refund.completed` |
| `kitchen.events` | ID заказа | `order.cooking`, `dish.prepared`, `order.ready` |

Событие содержит `id`, `type`, `topic`, `key`, `at` и `data`. Kafka может доставить одно событие повторно. Потребитель сохраняет ID в той же транзакции, что и изменение своего состояния. Неразобранные сообщения и исчерпанные попытки попадают в топик `<topic>.dlq`.

## Интерфейсы и окружение

Публичный браузерный REST идёт через BFF. Его access и refresh cookies имеют HttpOnly, access токен на обычных вызовах становится bearer-заголовком перед шлюзом. WebSocket принимает access cookie только при upgrade, проверяет Origin и принадлежность заказа. Внутренние gRPC и REST методы требуют отдельный ключ и недоступны на публичном маршруте Gateway.

Локальные контейнеры публикуют только Next.js и Gateway на loopback. Нагрузочный тест следует запускать на тестовом окружении с тестовыми данными. Файл `.env.example` перечисляет настройки запуска. Для внешнего подключения требуется HTTPS и конфигурация веб-адреса и WebSocket.

## Иллюстрации интерфейса

Фотографии сгенерированы встроенным ImageGen для демонстрационного меню. Итоговые файлы находятся в `web/public/`: `pasta.webp`, `burrata.webp`, `tart.webp`, `lemonade.webp`. Для каждой позиции использован отдельный запрос на горизонтальную реалистичную ресторанную фотографию без текста. Общее оформление — тёплый свет и фактурная сервировка бистро. Сюжеты — тальятелле с грибами, буррата с томатами, шоколадный тарт и лимонад с розмарином.
