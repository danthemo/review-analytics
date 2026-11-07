import json
import logging
import os
import sys
import time

from analyzer import SentimentAnalyzer

logging.basicConfig(
    level=logging.INFO,
    format="[%(asctime)s] [%(levelname)s] [%(name)s] %(message)s",
)
logger = logging.getLogger("ml_worker")


def run_worker():
    amqp_url = os.getenv("RABBITMQ_URL", "amqp://guest:guest@rabbitmq:5672/")
    task_queue = os.getenv("TASK_QUEUE", "tasks.ml")

    logger.info("Initializing ML Sentiment Analyzer...")
    analyzer = SentimentAnalyzer()

    import pika

    # Connection retry loop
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

    logger.info(f"ML Worker ready and listening on queue '{task_queue}'...")

    def on_request(ch, method, props, body):
        try:
            payload = json.loads(body.decode("utf-8"))
            task_id = payload.get("task_id", "")
            reviews = payload.get("reviews", [])
            logger.info(f"Received ML task {task_id} with {len(reviews)} reviews")

            results = analyzer.predict_batch(reviews)
            response = {
                "task_id": task_id,
                "status": "success",
                "results": results,
            }
        except Exception as e:
            logger.error(f"Failed to process task: {e}")
            response = {
                "task_id": payload.get("task_id", "") if "payload" in locals() else "",
                "status": "error",
                "results": [],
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
                body=json.dumps(response),
            )
        ch.basic_ack(delivery_tag=method.delivery_tag)
        logger.info(f"Completed and replied to ML task {response.get('task_id')}")

    channel.basic_consume(queue=task_queue, on_message_callback=on_request)

    try:
        channel.start_consuming()
    except KeyboardInterrupt:
        logger.info("Stopping ML Worker...")
        channel.stop_consuming()
        connection.close()


def run_test():
    logger.info("Running standalone self-test for SentimentAnalyzer...")
    analyzer = SentimentAnalyzer()
    test_reviews = [
        {"id": 1, "text": "Отличный товар, быстрая доставка, очень доволен!"},
        {"id": 2, "text": "Ужасное качество, сломался в первый же день. Возврат."},
        {"id": 3, "text": "Обычная коробка, ничего особенного."},
    ]
    results = analyzer.predict_batch(test_reviews)
    print(json.dumps(results, ensure_ascii=False, indent=2))
    assert results[0]["sentiment"] == "positive", f"Expected positive, got {results[0]['sentiment']}"
    assert results[1]["sentiment"] == "negative", f"Expected negative, got {results[1]['sentiment']}"
    assert results[2]["sentiment"] == "neutral", f"Expected neutral, got {results[2]['sentiment']}"
    logger.info("Self-test completed successfully!")


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "--test":
        run_test()
    else:
        run_worker()
