import logging
import re
from urllib.parse import parse_qs, urlencode, urlparse, urlunparse
from playwright.async_api import async_playwright, TimeoutError as PlaywrightTimeoutError

logger = logging.getLogger("parser_ozon")


async def collect_ozon_reviews(
    query: str,
    search_url: str | None = None,
    product_url: str | None = None,
    headless: bool = False,
) -> list[dict]:
    logger.info(f"Starting Ozon scrape for query: '{query}', product_url: '{product_url}'")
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
            if product_url:
                final_product_url = product_url
            else:
                if search_url:
                    target_search_url = replace_query_text(search_url, query)
                else:
                    target_search_url = make_ozon_search_url(query)

                logger.info(f"Navigating to Ozon search: {target_search_url}")
                await page.goto(target_search_url, wait_until="domcontentloaded", timeout=30_000)
                await page.wait_for_timeout(4000)

                final_product_url = await get_first_ozon_product_url(page)
                if not final_product_url:
                    logger.warning("Could not find first product card on Ozon search page")
                    return []

            logger.info(f"Navigating to Ozon product page: {final_product_url}")
            await page.goto(final_product_url, wait_until="domcontentloaded", timeout=30_000)
            await page.wait_for_timeout(4000)

            await open_reviews_like_user(page, final_product_url)
            await scroll_to_reviews_section(page)
            await scroll_reviews(page)

            raw_reviews = await extract_ozon_reviews(page)
            logger.info(f"Successfully scraped {len(raw_reviews)} reviews from Ozon")

            normalized = []
            for r in raw_reviews:
                normalized.append({
                    "marketplace_review_id": None,
                    "text": r["text"],
                    "author": None,
                    "source": "ozon",
                    "marketplace_rating": None,
                    "published_at": None,
                })
            return normalized

        except PlaywrightTimeoutError as e:
            logger.warning(f"Ozon Playwright timeout: {e}")
            return []
        except Exception as e:
            logger.warning(f"Ozon scraping encountered an error: {e}")
            return []
        finally:
            await browser.close()


def make_ozon_search_url(query: str) -> str:
    params = {"text": query, "from_global": "true"}
    return "https://www.ozon.ru/search/?" + urlencode(params)


def replace_query_text(url: str, query: str) -> str:
    parsed = urlparse(url)
    query_params = parse_qs(parsed.query)
    query_params["text"] = [query]
    new_query = urlencode(query_params, doseq=True)
    return urlunparse((parsed.scheme, parsed.netloc, parsed.path, "", new_query, ""))


async def get_first_ozon_product_url(page) -> str | None:
    links = await page.locator('a[href*="/product/"]').evaluate_all(
        "els => els.map(a => a.href).filter(Boolean)"
    )
    cleaned = []
    for link in links:
        if "/product/" not in link or "/reviews" in link or "/questions" in link:
            continue
        clean_url = link.split("#")[0]
        if clean_url not in cleaned:
            cleaned.append(clean_url)
    return cleaned[0] if cleaned else None


async def open_reviews_like_user(page, product_url: str) -> str:
    reviews_url = make_ozon_reviews_url(product_url)
    try:
        await page.goto(reviews_url, wait_until="domcontentloaded", timeout=20_000)
        await page.wait_for_timeout(3000)
    except Exception:
        pass
    return page.url


def make_ozon_reviews_url(product_url: str) -> str:
    parsed = urlparse(product_url)
    query_params = parse_qs(parsed.query)
    query_params["tab"] = ["reviews"]
    query_params["reviewsVariantMode"] = ["2"]
    query_params["oos_search"] = ["false"]
    new_query = urlencode(query_params, doseq=True)
    return urlunparse((parsed.scheme, parsed.netloc, parsed.path, "", new_query, ""))


async def scroll_to_reviews_section(page):
    for i in range(20):
        if await has_reviews_loaded(page):
            return
        await page.mouse.wheel(0, 700)
        await page.wait_for_timeout(500)


async def has_reviews_loaded(page) -> bool:
    count = await page.locator("[data-review-uuid]").count()
    if count > 0:
        return True
    body_text = await page.locator("body").inner_text()
    markers = ["Вам помог этот отзыв?", "Отзывы о товаре", "Отзывы покупателей"]
    return any(marker in body_text for marker in markers)


async def scroll_reviews(page):
    previous_count = -1
    same_count = 0
    for _ in range(30):
        current_count = await page.locator("[data-review-uuid]").count()
        await page.mouse.wheel(0, 650)
        await page.wait_for_timeout(600)
        new_count = await page.locator("[data-review-uuid]").count()
        if new_count == previous_count:
            same_count += 1
        else:
            same_count = 0
        previous_count = new_count
        if new_count > 0 and same_count >= 5:
            break


async def extract_ozon_reviews(page) -> list[dict]:
    raw_reviews = await page.evaluate(
        """
        () => {
            const result = [];
            const reviewNodes = Array.from(document.querySelectorAll('[data-review-uuid]'));
            function norm(t) { return (t || '').replace(/\\s+/g, ' ').trim(); }
            for (const review of reviewNodes) {
                const candidates = Array.from(review.querySelectorAll('span, div'))
                    .map(el => norm(el.innerText))
                    .filter(Boolean)
                    .filter(t => t.length >= 10 && t.length <= 2500);
                if (candidates.length > 0) {
                    candidates.sort((a, b) => b.length - a.length);
                    result.push(candidates[0]);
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
        if len(cleaned) < 5 or cleaned in seen:
            continue
        seen.add(cleaned)
        result.append({"text": cleaned})
    return result
