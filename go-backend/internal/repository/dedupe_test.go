package repository

import (
	"testing"
)

func TestMakeDedupeKeyWithMarketplaceID(t *testing.T) {
	mpID1 := "rev-12345"
	mpID2 := "rev-12345"
	mpID3 := "rev-99999"

	key1 := MakeDedupeKey(1, &mpID1, "Great product")
	key2 := MakeDedupeKey(1, &mpID2, "Great product modified")
	key3 := MakeDedupeKey(1, &mpID3, "Great product")
	keyDifferentProduct := MakeDedupeKey(2, &mpID1, "Great product")

	// Key should be deterministic based on productID and marketplaceID
	if key1 != key2 {
		t.Fatalf("expected identical keys for same productID and marketplaceID, got %s vs %s", key1, key2)
	}
	if key1 == key3 {
		t.Fatalf("expected different keys for different marketplace IDs")
	}
	if key1 == keyDifferentProduct {
		t.Fatalf("expected different keys for different product IDs")
	}
}

func TestMakeDedupeKeyWithTextHash(t *testing.T) {
	key1 := MakeDedupeKey(1, nil, "   Awesome keyboard!   ")
	key2 := MakeDedupeKey(1, nil, "Awesome keyboard!")
	key3 := MakeDedupeKey(1, nil, "Terrible keyboard!")

	// Trimmed text should produce identical dedupe key
	if key1 != key2 {
		t.Fatalf("expected identical keys after trimming whitespace, got %s vs %s", key1, key2)
	}
	if key1 == key3 {
		t.Fatalf("expected different keys for different text")
	}
}
