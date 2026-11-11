import logging
import re
from urllib.parse import quote
from playwright.async_api import async_playwright, TimeoutError as PlaywrightTimeoutError

logger = logging.getLogger("parser_wildberries")


async def collect_wb_reviews(
    query: str,
    search_url: str | None = None,
    product_url: str | None = None,
    headless: bool = False,
) -> list[dict]:
    logger.info(f"Starting Wildberries scrape. Query: '{query}', headless: {headless}")
    
    async with async_playwright() as p:
        # Если headless=False (мы отлаживаем), добавляем slow_mo, чтобы видеть действия глазами
        launch_args = {
            "headless": headless,
            "args": [
                "--disable-blink-features=AutomationControlled",
                "--no-sandbox",
                "--disable-dev-shm-usage",
            ],
        }
        if not headless:
            launch_args["slow_mo"] = 150  # Замедление в 150мс только при отладке

        browser = await p.chromium.launch(**launch_args)

        context = await browser.new_context(
            viewport={"width": 1440, "height": 1000},
            locale="ru-RU",
            user_agent="Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36",
        )
        page = await context.new_page()

        try:
            if product_url:
                final_product_url = product_url
            else:
                if search_url:
                    target_search_url = search_url.replace("search=", f"search={quote(query)}")
                else:
                    target_search_url = make_wb_search_url(query)

                logger.info(f"1. Переходим на страницу поиска: {target_search_url}")
                await page.goto(target_search_url, wait_until="domcontentloaded", timeout=30_000)
                await page.wait_for_timeout(4000) # Ждем отработки JS и проверок WB

                final_product_url = await get_first_wb_product_url(page)
                if not final_product_url:
                    logger.warning("Не удалось найти первую карточку товара на странице поиска")
                    return []

            logger.info(f"2. Переходим на страницу товара: {final_product_url}")
            await page.goto(final_product_url, wait_until="domcontentloaded", timeout=30_000)
            await page.wait_for_timeout(3000)

            reviews_url = make_wb_reviews_url(final_product_url)
            logger.info(f"3. Переходим на страницу отзывов: {reviews_url}")
            await page.goto(reviews_url, wait_until="domcontentloaded", timeout=20_000)
            await page.wait_for_timeout(3000)

            logger.info("4. Начинаем прокрутку страницы для загрузки отзывов...")
            await scroll_to_reviews_section(page)
            await scroll_reviews(page)

            logger.info("5. Извлекаем текст отзывов...")
            raw_reviews = await extract_wb_reviews(page)
            logger.info(f"✅ Успешно собрано {len(raw_reviews)} отзывов.")

            normalized = []
            for r in raw_reviews:
                normalized.append({
                    "marketplace_review_id": None,
                    "text": r["text"],
                    "author": None,
                    "source": "wildberries",
                    "marketplace_rating": None,
                    "published_at": None,
                })
            return normalized

        except PlaywrightTimeoutError as e:
            logger.error(f"Timeout при работе с Wildberries: {e}")
            return []
        except Exception as e:
            logger.error(f"Критическая ошибка при парсинге Wildberries: {e}")
            return []
        finally:
            await browser.close()


def make_wb_search_url(query: str) -> str:
    return f"https://www.wildberries.ru/catalog/0/search.aspx?search={quote(query)}"


async def get_first_wb_product_url(page) -> str | None:
    try:
        first_card = page.locator('article.product-card').first
        await first_card.wait_for(state="visible", timeout=10000)
        
        nm_id = await first_card.get_attribute("data-nm-id")
        if nm_id:
            return f"https://www.wildberries.ru/catalog/{nm_id}/detail.aspx"
        
        link = await first_card.locator('a[data-testid="product-card-link"]').get_attribute("href")
        if link:
            match = re.search(r'/catalog/(\d+)/', link)
            if match:
                return f"https://www.wildberries.ru/catalog/{match.group(1)}/detail.aspx"
        return None
    except Exception as e:
        logger.warning(f"Ошибка при поиске URL первого товара: {e}")
        return None


def make_wb_reviews_url(product_url: str) -> str:
    clean_url = product_url.split('?')[0].rstrip('/')
    if clean_url.endswith('feedbacks'):
        return clean_url
    return re.sub(r'detail\.aspx$', 'feedbacks', clean_url)


async def scroll_to_reviews_section(page):
    for i in range(15):
        if await has_reviews_loaded(page):
            logger.info("Секция отзывов найдена.")
            return
        await page.mouse.wheel(0, 800)
        await page.wait_for_timeout(600)


async def has_reviews_loaded(page) -> bool:
    count = await page.locator('[class*="textItem"]').count()
    if count > 0:
        return True
    body_text = await page.locator("body").inner_text()
    markers = ["Отзывы о товаре", "Покупатели рекомендуют", "Нет отзывов"]
    return any(marker in body_text for marker in markers)


async def scroll_reviews(page):
    previous_count = -1
    same_count = 0
    for _ in range(40):
        current_count = await page.locator('[class*="textItem"]').count()
        await page.mouse.wheel(0, 700)
        await page.wait_for_timeout(800)
        
        new_count = await page.locator('[class*="textItem"]').count()
        
        if new_count == previous_count:
            same_count += 1
        else:
            same_count = 0
        previous_count = new_count
        
        if new_count > 0 and same_count >= 4:
            logger.info(f"Прокрутка завершена. Всего отзывов на странице: {new_count}")
            break


async def extract_wb_reviews(page) -> list[dict]:
    raw_reviews = await page.evaluate(
        """
        () => {
            const result = [];
            const reviewNodes = Array.from(document.querySelectorAll('[class*="textItem"]'));
            function norm(t) { return (t || '').replace(/\\s+/g, ' ').trim(); }
            
            for (const node of reviewNodes) {
                const text = norm(node.innerText);
                if (text.length >= 15 && text.length <= 2000) {
                    result.push(text);
                }
            }
            return result;
        }
        """
    )
    
    result = []
    seen = set()
    for text in raw_reviews:
        cleaned = text.strip()
        if len(cleaned) < 10 or cleaned in seen:
            continue
        seen.add(cleaned)
        result.append({"text": cleaned})
    return result