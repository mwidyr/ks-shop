package handlers

import "testing"

func TestNormSKUAndPhoneAndDate(t *testing.T) {
	if normSKU("C003REDFREESIZE") != normSKU("c003-red-freesize") {
		t.Fatal("3PL and internal SKU formats must compare equal")
	}
	for in, want := range map[string]string{"0975426735": "0975426735", "+886 975-426-735": "0975426735", "975426735": "0975426735"} {
		if got := normPhone(in); got != want {
			t.Fatalf("normPhone(%q)=%q want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"2026-11-17 17:27:48": "2026-11-17", "2026/12/7": "2026-12-07", "": "", "abc": ""} {
		if got := returnDate(in); got != want {
			t.Fatalf("returnDate(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCompareReturn(t *testing.T) {
	order := []orderLine{{"C003-RED-FREESIZE", 1}, {"C003-BLACK-FREESIZE", 1}}
	_, ok := compareReturn(order, []returnLine{{"C003REDFREESIZE", "a", 1, 1}, {"C003BLACKFREESIZE", "b", 1, 1}})
	if !ok {
		t.Fatal("identical items must match")
	}
	rows, ok := compareReturn(order, []returnLine{{"C003REDFREESIZE", "a", 1, 1}})
	if ok || resultOf(rows, "C003-BLACK-FREESIZE") != "missing" {
		t.Fatalf("a missing item is an exception: %+v", rows)
	}
	rows, ok = compareReturn(order, []returnLine{{"C003REDFREESIZE", "a", 1, 1}, {"C003BLACKFREESIZE", "b", 1, 1}, {"X1", "x", 1, 1}})
	if ok || resultOf(rows, "X1") != "extra" {
		t.Fatalf("an extra item is an exception: %+v", rows)
	}
	rows, ok = compareReturn(order, []returnLine{{"C003REDFREESIZE", "a", 2, 1}, {"C003BLACKFREESIZE", "b", 1, 1}})
	if ok || resultOf(rows, "C003-RED-FREESIZE") != "qty_mismatch" {
		t.Fatalf("expected != received is an exception: %+v", rows)
	}
	rows, ok = compareReturn(order, []returnLine{{"C003REDFREESIZE", "a", 2, 2}, {"C003BLACKFREESIZE", "b", 1, 1}})
	if ok || resultOf(rows, "C003-RED-FREESIZE") != "qty_mismatch" {
		t.Fatalf("received != ordered is an exception: %+v", rows)
	}
}

func resultOf(rows []compareRow, sku string) string {
	for _, r := range rows {
		if r.SKU == sku {
			return r.Result
		}
	}
	return ""
}
