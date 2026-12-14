package handlers

import (
	"regexp"
	"sort"
	"strings"
)

// Pure matching rules of the Return Management import (see return_import.go for the database side).

var nonAlnum = regexp.MustCompile(`[^A-Z0-9]`)

// normSKU makes a 3PL SKU (C003REDFREESIZE) and the internal one (C003-RED-FREESIZE) comparable.
func normSKU(s string) string { return nonAlnum.ReplaceAllString(strings.ToUpper(s), "") }

var returnNonDigit = regexp.MustCompile(`\D`)

// normPhone is a Taiwan mobile number as 09xxxxxxxx: digits only, +886 / 886 / a missing leading 0 accepted.
func normPhone(p string) string {
	d := returnNonDigit.ReplaceAllString(p, "")
	switch {
	case strings.HasPrefix(d, "886") && len(d) >= 11:
		return "0" + d[3:]
	case len(d) == 9 && strings.HasPrefix(d, "9"):
		return "0" + d
	}
	return d
}

// returnDate keeps only the Taiwan calendar date (YYYY-MM-DD) of the Excel's 建單時間, exactly as written: no time zone
// conversion. "" when the cell holds no date.
func returnDate(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "/", "-"))
	m := regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})`).FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	mo, d := m[2], m[3]
	if len(mo) == 1 {
		mo = "0" + mo
	}
	if len(d) == 1 {
		d = "0" + d
	}
	return m[1] + "-" + mo + "-" + d
}

type returnLine struct {
	SKU      string `json:"sku"`
	Name     string `json:"name"`
	Expected int    `json:"expected"` // 應收
	Received int    `json:"received"` // 實收
}

type orderLine struct {
	SKU string // the internal SKU as shown
	Qty int
}

type compareRow struct {
	SKU      string `json:"sku"`
	Name     string `json:"name,omitempty"`
	OrderQty int    `json:"order_qty"`
	Expected int    `json:"expected_qty"`
	Received int    `json:"received_qty"`
	Result   string `json:"result"` // matched, missing, extra, qty_mismatch
}

// compareReturn sets the order's items against the returned lines, per normalised SKU. A line is matched only when
// the received quantity equals both the ordered and the expected (應收) quantity.
func compareReturn(order []orderLine, lines []returnLine) (rows []compareRow, allMatched bool) {
	type agg struct {
		sku, name           string
		orderQty, exp, recv int
		inOrder, inReturn   bool
	}
	by := map[string]*agg{}
	var keys []string
	get := func(k string) *agg {
		if a, ok := by[k]; ok {
			return a
		}
		a := &agg{}
		by[k] = a
		keys = append(keys, k)
		return a
	}
	for _, o := range order {
		a := get(normSKU(o.SKU))
		if a.sku == "" {
			a.sku = o.SKU
		}
		a.orderQty += o.Qty
		a.inOrder = true
	}
	for _, l := range lines {
		a := get(normSKU(l.SKU))
		if a.sku == "" {
			a.sku = l.SKU
		}
		if a.name == "" {
			a.name = l.Name
		}
		a.exp += l.Expected
		a.recv += l.Received
		a.inReturn = true
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := by[keys[i]], by[keys[j]]
		if a.inOrder != b.inOrder {
			return a.inOrder // the order's own items first, unexpected extras last
		}
		return a.sku < b.sku
	})
	allMatched = true
	for _, k := range keys {
		a := by[k]
		r := compareRow{SKU: a.sku, Name: a.name, OrderQty: a.orderQty, Expected: a.exp, Received: a.recv}
		switch {
		case a.inOrder && (!a.inReturn || a.recv == 0):
			r.Result = "missing"
		case !a.inOrder:
			r.Result = "extra"
		case a.recv != a.orderQty || a.recv != a.exp:
			r.Result = "qty_mismatch"
		default:
			r.Result = "matched"
		}
		if r.Result != "matched" {
			allMatched = false
		}
		rows = append(rows, r)
	}
	return rows, allMatched
}

// shippedForReturn: only an order that has left the warehouse can be marked Returned by the import.
func shippedForReturn(status string) bool {
	return status == "shipped" || status == "arrived" || status == "delivered" || status == "return"
}
