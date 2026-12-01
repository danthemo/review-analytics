import asyncio
import logging
from wildberries import collect_wb_reviews

# Настраиваем красивое логирование в консоль
logging.basicConfig(level=logging.INFO, format="%(levelname)s: %(message)s")

async def main():
    print("🚀 Запускаем отладку Wildberries...")
    print("💡 Сейчас откроется браузер. Если появится капча - реши её вручную, скрипт подождет.")
    
    # ВАЖНО: headless=False откроет браузер, чтобы ты всё видел!
    reviews = await collect_wb_reviews(
        query="игровая мышь",
        headless=False 
    )
    
    print(f"\n✅ ГОТОВО! Собрано {len(reviews)} отзывов.")
    if reviews:
        print("Первые 3 отзыва:")
        for i, r in enumerate(reviews[:3], 1):
            print(f"{i}. {r['text']}")

if __name__ == "__main__":
    asyncio.run(main())