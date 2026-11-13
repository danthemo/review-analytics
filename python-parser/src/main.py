import asyncio
import json
import logging
import os
import sys
import time

logging.basicConfig(
    level=logging.INFO,
    format="[%(asctime)s] [%(levelname)s] [%(name)s] %(message)s",
)
logger = logging.getLogger("parser_worker")


async def process_task(payload: dict) -> dict:
    task_id = payload.get("task_id", "")
    marketplace = payload.get("marketplace", "").lower()
    query = payload.get("query", "")
    product_url = payload.get("product_url")

    logger.info(f"Processing parser task: {task_id}, marketplace: '{marketplace}', query: '{query}'")

    reviews = []
    error_msg = ""

    # По умолчанию headless=False (браузеры работают в полноценном графическом режиме на виртуальном экране Xvfb :99)
    parser_headless = os.getenv("PARSER_HEADLESS", "false").lower() == "true"
    wb_headless = os.getenv("WB_HEADLESS", "false").lower() == "true" if "WB_HEADLESS" in os.environ else parser_headless

    try:
        if marketplace == "ozon":
            from ozon import collect_ozon_reviews
            reviews = await collect_ozon_reviews(query=query, product_url=product_url, headless=parser_headless)
            
        elif marketplace in ("wildberries", "wb"):
            from wildberries import collect_wb_reviews
            reviews = await collect_wb_reviews(
                query=query, 
                product_url=product_url,
                headless=wb_headless
            )
            
        elif marketplace in ("yandex", "yandex_market", "yandex-market"):
            from yandex_market import collect_yandex_market_reviews
            reviews = await collect_yandex_market_reviews(query=query, headless=parser_headless)
            
        else:
            error_msg = f"Unsupported marketplace: {marketplace}"
            logger.warning(error_msg)
            
    except Exception as e:
        error_msg = str(e)
        logger.warning(
            f"[PARSER-WORKER] [WARN] Parser for '{marketplace}' encountered an issue with query '{query}': {e}. "
            f"(Note: Marketplace anti-bot protection/captchas may require active session cookies or proxies; "
            f"user requested this logic be left for user-side parser tuning)."
        )

    # Если reviews не пустой ИЛИ error_msg пустой (значит просто ничего не нашли, но ошибки нет), считаем успехом
    status = "success" if (reviews or not error_msg) else "failed"
    
    return {
        "task_id": task_id,
        "status": status,
        "reviews": reviews,
        "error": error_msg,
    }


def run_worker():
    amqp_url = os.getenv("RABBITMQ_URL", "amqp://guest:guest@rabbitmq:5672/")
    task_queue = os.getenv("TASK_QUEUE", "tasks.parser")

    import pika

    connection = None
    for attempt in range(1, 20):
        try:
            logger.info(f"Connecting to RabbitMQ at {amqp_url} (attempt {attempt})...")
            parameters = pika.URLParameters(amqp_url)
            connection = pika.BlockingConnection(parameters)
            break
        except Exception as e:
            logger.warning(f"RabbitMQ connection failed: {e}. Retrying in 3s...")
            time.sleep(3)

    if not connection:
        logger.error("Could not connect to RabbitMQ after retries. Exiting.")
        sys.exit(1)

    channel = connection.channel()
    channel.queue_declare(queue=task_queue, durable=True)
    channel.basic_qos(prefetch_count=1)

    logger.info(f"Parser Worker ready and listening on queue '{task_queue}'...")

    loop = asyncio.new_event_loop()
    asyncio.set_event_loop(loop)

    def on_request(ch, method, props, body):
        try:
            payload = json.loads(body.decode("utf-8"))
            response = loop.run_until_complete(process_task(payload))
        except Exception as e:
            logger.error(f"Task execution error: {e}")
            response = {
                "task_id": payload.get("task_id", "") if isinstance(payload, dict) else "",
                "status": "failed",
                "reviews": [],
                "error": str(e),
            }

        if props.reply_to:
            ch.basic_publish(
                exchange="",
                routing_key=props.reply_to,
                properties=pika.BasicProperties(
                    correlation_id=props.correlation_id,
                    content_type="application/json",
                ),
                body=json.dumps(response, ensure_ascii=False),
            )
        ch.basic_ack(delivery_tag=method.delivery_tag)
        logger.info(f"Completed and replied to parser task {response.get('task_id')}")

    channel.basic_consume(queue=task_queue, on_message_callback=on_request)

    try:
        channel.start_consuming()
    except KeyboardInterrupt:
        logger.info("Stopping Parser Worker...")
        channel.stop_consuming()
        connection.close()


def run_test():
    logger.info("Running standalone self-test for parser worker...")
    
    # Тест неподдерживаемого маркетплейса
    payload_unsupported = {"task_id": "test-1", "marketplace": "unsupported", "query": "test"}
    loop = asyncio.new_event_loop()
    res_unsupported = loop.run_until_complete(process_task(payload_unsupported))
    print("\n--- Test: Unsupported Marketplace ---")
    print(json.dumps(res_unsupported, ensure_ascii=False, indent=2))
    assert res_unsupported["status"] == "failed"
    
    # Тест Wildberries (раскомментируй, чтобы проверить локально, убедившись, что wildberries.py существует)
    # payload_wb = {"task_id": "test-wb-1", "marketplace": "wildberries", "query": "игровой руль"}
    # res_wb = loop.run_until_complete(process_task(payload_wb))
    # print("\n--- Test: Wildberries ---")
    # print(json.dumps(res_wb, ensure_ascii=False, indent=2))
    
    logger.info("Self-test completed successfully!")


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "--test":
        run_test()
    else:
        run_worker()