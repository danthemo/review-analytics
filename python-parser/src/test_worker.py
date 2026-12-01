import os
import sys
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from main import process_task


class ParserWorkerTests(unittest.IsolatedAsyncioTestCase):
    async def test_marketplace_routing(self):
        for market, module, function in [
            ("WB", "wildberries", "collect_wb_reviews"),
            ("ozon", "ozon", "collect_ozon_reviews"),
            ("yandex-market", "yandex_market", "collect_yandex_market_reviews"),
        ]:
            with self.subTest(market=market):
                reviews = [{"text": "Отзыв"}]
                collect = AsyncMock(return_value=reviews)
                fake = SimpleNamespace(**{function: collect})
                with patch.dict(sys.modules, {module: fake}), patch.dict(
                    os.environ, PARSER_HEADLESS="true", WB_HEADLESS="false"
                ):
                    result = await process_task({"task_id": "42", "marketplace": market,
                                                 "query": "мышь", "product_url": "https://example.org"})
                args = {"query": "мышь", "headless": market != "WB"}
                if module != "yandex_market":
                    args["product_url"] = "https://example.org"
                collect.assert_awaited_once_with(**args)
                self.assertEqual(result, {"task_id": "42", "status": "success",
                                          "reviews": reviews, "error": ""})

    async def test_unknown_marketplace(self):
        result = await process_task({"marketplace": "unknown"})
        self.assertEqual(result["status"], "failed")
        self.assertIn("unknown", result["error"])

    async def test_timeout_is_reported(self):
        collect = AsyncMock(side_effect=TimeoutError("request timed out"))
        with patch.dict(sys.modules, {"ozon": SimpleNamespace(collect_ozon_reviews=collect)}):
            result = await process_task({"task_id": "5", "marketplace": "ozon"})
        self.assertEqual(result, {"task_id": "5", "status": "failed",
                                  "reviews": [], "error": "request timed out"})

    async def test_empty_search_is_successful(self):
        collect = AsyncMock(return_value=[])
        with patch.dict(sys.modules, {"ozon": SimpleNamespace(collect_ozon_reviews=collect)}):
            result = await process_task({"marketplace": "ozon"})
        self.assertEqual(result["status"], "success")
        self.assertEqual(result["reviews"], [])
        self.assertEqual(result["error"], "")
