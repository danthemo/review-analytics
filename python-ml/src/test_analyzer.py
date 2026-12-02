import unittest
from tempfile import TemporaryDirectory

from analyzer import SentimentAnalyzer


class AnalyzerTests(unittest.TestCase):
    def setUp(self):
        directory = TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.analyzer = SentimentAnalyzer(directory.name)

    def test_normalizes_whitespace(self):
        text = "  Очень\xa0 \t хороший\nтовар "
        self.assertEqual(self.analyzer.normalize_text(text), "Очень хороший товар")

    def test_fallback_preserves_ids_and_order(self):
        items = [{"id": 7, "text": "ОТЛИЧНО"}, {"id": 4, "text": "Ужасно"},
                 {"id": 1, "text": "Цвет белый"}]
        results = self.analyzer.predict_batch(items)
        self.assertEqual([(r["id"], r["sentiment"]) for r in results],
                         [(7, "positive"), (4, "negative"), (1, "neutral")])
        for result in results:
            self.assertNotIn("error", result)
            self.assertTrue(0 <= result["confidence"] <= 1)

    def test_missing_or_blank_text(self):
        for item in [{"id": 1}, {"id": 1, "text": " \n\t"}]:
            self.assertEqual(self.analyzer.predict_batch([item]),
                             [{"id": 1, "sentiment": "neutral", "confidence": 0.5}])

    def test_bad_review_does_not_abort_batch(self):
        with self.assertLogs("ml_analyzer", level="ERROR"):
            bad, good = self.analyzer.predict_batch(
                [{"id": 1, "text": None}, {"id": 2, "text": "Супер"}])
        self.assertTrue(bad["error"])
        self.assertEqual(bad["id"], 1)
        self.assertEqual((good["id"], good["sentiment"]), (2, "positive"))
