import test from "node:test";
import assert from "node:assert/strict";
import { formatRating, formatPercent, formatDate, formatShortDate } from "../src/utils/format.ts";

test("ratings keep two decimal places", () => {
  assert.equal(formatRating(3), "3.00");
  assert.equal(formatRating(4.667), "4.67");
});

test("percentages are already scaled to 100", () => {
  assert.equal(formatPercent(0), "0.0%");
  assert.equal(formatPercent(72.38), "72.4%");
  assert.equal(formatPercent(100), "100.0%");
});

test("review dates show local time only in the detailed view", () => {
  const local = "2025-03-14T17:32:00";
  const short = formatShortDate(local);
  assert.match(short, /14.*мар.*2025/u);
  assert.doesNotMatch(short, /17:32/);
  assert.match(formatDate(local), /14.*мар.*2025.*17:32/u);
});
