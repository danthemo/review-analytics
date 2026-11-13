import logging
import re
from urllib.parse import quote, urlparse, urlunparse
from playwright.async_api import async_playwright, TimeoutError as PlaywrightTimeoutError

logger = logging.getLogger("parser_yandex_market")


async def collect_yandex_market_reviews(
    query: str,
    headless: bool = True,
    product_candidates_limit: int = 5,
) -> list[dict]:
    logger.info(f"Starting Yandex Market scrape for query: '{query}'")
    search_url = f"https://market.yandex.ru/search?text={quote(query)}"

    async with async_playwright() as p:
        browser = await p.chromium.launch(
            headless=headless,
            args=[
                "--disable-blink-features=AutomationControlled",
                "--no-sandbox",
                "--disable-dev-shm-usage",
            ],
        )

        context = await browser.new_context(
            viewport={"width": 1440, "height": 1000},
            locale="ru-RU",
            user_agent=(
                "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) "
                "AppleWebKit/537.36 (KHTML, like Gecko) "
                "Chrome/126.0.0.0 Safari/537.36"
            ),
        )

        page = await context.new_page()

        try:
            logger.info(f"Navigating to Yandex Market search: {search_url}")
            await page.goto(search_url, wait_until="domcontentloaded", timeout=30_000)
            await page.wait_for_timeout(3000)

            product_url = await get_best_product_url(page, product_candidates_limit)
            if not product_url:
                logger.warning("Could not find product on Yandex Market search")
                return []

            reviews_url = make_reviews_url(product_url)
            logger.info(f"Navigating to Yandex Market reviews: {reviews_url}")
            await page.goto(reviews_url, wait_until="domcontentloaded", timeout=30_000)
            await page.wait_for_timeout(3000)

            await scroll_until_reviews_loaded(page)
            raw_reviews = await extract_reviews(page)
            logger.info(f"Scraped {len(raw_reviews)} reviews from Yandex Market")

            normalized = []
            for r in raw_reviews:
                normalized.append({
                    "marketplace_review_id": None,
                    "text": r["text"],
                    "author": None,
                    "source": "yandex_market",
                    "marketplace_rating": None,
                    "published_at": None,
                })
            return normalized

        except PlaywrightTimeoutError as e:
            logger.warning(f"Yandex Market Playwright timeout: {e}")
            return []
        except Exception as e:
            logger.warning(f"Yandex Market scraping error: {e}")
            return []
        finally:
            await browser.close()


async def get_best_product_url(page, limit: int = 5) -> str | None:
    links = await page.locator('a[href*="/card/"]').evaluate_all(
        """
        els => els
            .map(a => a.href)
            .filter(href => href && href.includes('/card/') && !href.includes('/reviews'))
            .map(href => href.split('#')[0])
        """
    )
    cleaned = []
    for link in links:
        if link not in cleaned:
            cleaned.append(link)
    return cleaned[0] if cleaned else None


def make_reviews_url(product_url: str) -> str:
    parsed = urlparse(product_url)
    path = parsed.path.rstrip("/")
    if not path.endswith("/reviews"):
        path += "/reviews"
    return urlunparse((parsed.scheme, parsed.netloc, path, "", "", ""))


async def scroll_until_reviews_loaded(page):
    prev_h = 0
    same_count = 0
    for _ in range(20):
        cur_h = await page.evaluate("document.body.scrollHeight")
        await page.mouse.wheel(0, 2000)
        await page.wait_for_timeout(700)
        if cur_h == prev_h:
            same_count += 1
        else:
            same_count = 0
        prev_h = cur_h
        if same_count >= 4:
            break


async def extract_reviews(page) -> list[dict]:
    values = await page.evaluate(
        """
        () => {
            const result = [];
            const nodes = Array.from(document.querySelectorAll('div, span, p'));
            function norm(t) { return (t || '').replace(/\\s+/g, ' ').trim(); }
            for (const el of nodes) {
                const text = norm(el.innerText);
                if (text.length >= 10 && text.length <= 1500) {
                    if (text.startsWith('Достоинства:') || text.startsWith('Недостатки:') || text.startsWith('Комментарий:')) {
                        result.push(text);
                    }
                }
            }
            return result;
        }
        """
    )
    result = []
    seen = set()
    for v in values:
        cleaned = re.sub(r"^(Достоинства|Недостатки|Комментарий):?\s*", "", v).strip()
        if len(cleaned) < 5 or cleaned in seen:
            continue
        seen.add(cleaned)
        result.append({"text": cleaned})
    return result
