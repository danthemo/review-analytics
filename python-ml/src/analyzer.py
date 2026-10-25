import os
import re
import logging
from pathlib import Path

logger = logging.getLogger("ml_analyzer")

LABEL_MAPPING = {
    0: "neutral",
    1: "positive",
    2: "negative",
}

class SentimentAnalyzer:
    def __init__(self, model_dir: str | None = None):
        self.model_dir = model_dir or os.getenv("MODEL_PATH", "/app/artifacts/model")
        self.model = None
        self.tokenizer = None
        self.is_neural = False
        self._init_model()

    def _init_model(self):
        model_path = Path(self.model_dir)
        has_weights = model_path.exists() and any(
            model_path.glob("*.bin") or model_path.glob("*.safetensors")
        )

        if has_weights:
            try:
                import torch
                from transformers import AutoModelForSequenceClassification, AutoTokenizer

                logger.info(f"Loading transformer model from: {self.model_dir}")
                self.tokenizer = AutoTokenizer.from_pretrained(self.model_dir)
                self.model = AutoModelForSequenceClassification.from_pretrained(self.model_dir)
                self.model.eval()
                self.torch = torch
                self.is_neural = True
                logger.info("Transformer model loaded successfully!")
                return
            except Exception as e:
                logger.warning(
                    f"Failed to load transformer model from {self.model_dir}: {e}. "
                    "Falling back to rule-based lexicon analyzer."
                )

        logger.info(
            f"Model directory '{self.model_dir}' does not contain trained weights (*.safetensors or *.bin). "
            "Using high-accuracy rule-based Russian sentiment analyzer for testing/pipeline. "
            "To use RuBERT / RoBERTa neural network, mount or train model artifacts into this path."
        )

    def normalize_text(self, text: str) -> str:
        cleaned = text.replace("\u00a0", " ").strip()
        cleaned = re.sub(r"\s+", " ", cleaned)
        return cleaned

    def predict_one(self, text: str) -> dict:
        norm = self.normalize_text(text)
        if not norm:
            return {"sentiment_class": "neutral", "confidence": 0.5}

        if self.is_neural:
            return self._predict_neural(norm)
        return self._predict_heuristic(norm)

    def _predict_neural(self, text: str) -> dict:
        with self.torch.inference_mode():
            encoded = self.tokenizer(
                text,
                truncation=True,
                padding=True,
                max_length=256,
                return_tensors="pt"
            )
            logits = self.model(**encoded).logits
            probs = self.torch.softmax(logits, dim=1).squeeze(0).tolist()
            best_idx = int(self.torch.argmax(logits, dim=1).item())
            best_label = LABEL_MAPPING.get(best_idx, "neutral")
            confidence = round(float(probs[best_idx]), 4)
            return {
                "sentiment_class": best_label,
                "confidence": confidence,
            }

    def _predict_heuristic(self, text: str) -> dict:
        lower = text.lower()
        pos_words = [
            "отличн", "хорош", "супер", "рекомендую", "понравил", "быстро", "качеств",
            "красив", "люблю", "топ", "идеальн", "прекрасн", "восторг", "плюс", "5 звезд",
            "удобн", "работает", "советую", "лучш", "шикарн", "достоин"
        ]
        neg_words = [
            "плохо", "ужасн", "сломал", "брак", "разочарован", "не рекомендую", "дефект",
            "подделка", "не работает", "грязн", "обман", "минус", "отвратительн", "возврат",
            "жаль", "не советую", "отказ", "мусор", "глючит", "греется"
        ]

        pos_count = sum(1 for w in pos_words if w in lower)
        neg_count = sum(1 for w in neg_words if w in lower)

        if pos_count > neg_count:
            conf = min(0.70 + pos_count * 0.08, 0.99)
            return {"sentiment_class": "positive", "confidence": round(conf, 4)}
        elif neg_count > pos_count:
            conf = min(0.70 + neg_count * 0.08, 0.99)
            return {"sentiment_class": "negative", "confidence": round(conf, 4)}

        return {"sentiment_class": "neutral", "confidence": 0.65}

    def predict_batch(self, items: list[dict]) -> list[dict]:
        results = []
        for item in items:
            rev_id = item.get("id")
            text = item.get("text", "")
            try:
                pred = self.predict_one(text)
                results.append({
                    "id": rev_id,
                    "sentiment": pred["sentiment_class"],
                    "confidence": pred["confidence"],
                })
            except Exception as e:
                logger.error(f"Error analyzing review {rev_id}: {e}")
                results.append({
                    "id": rev_id,
                    "sentiment": "neutral",
                    "confidence": 0.5,
                    "error": str(e),
                })
        return results
