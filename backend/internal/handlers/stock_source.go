package handlers

import (
	"context"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

// actualFrom3PL reports whether Actual Stock (stock_buckets.available_stock) is owned by the 3PL
// inventory import. On by default; set ACTUAL_STOCK_FROM_3PL=false to restore the old behaviour
// where receiving, shipping and returns move Actual themselves.
//
// While on, only TPLApply and a Superuser's manual edit write Actual. Receiving, shipment and
// return still write their stock_movements rows (they are the once-only guards and the audit
// trail) and still move Incoming / Broken / the derived Ordered - they just leave Actual alone.
func actualFrom3PL() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ACTUAL_STOCK_FROM_3PL"))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

type keepActualKey struct{}

// keepActualStock marks a request whose stock movements must never move Actual Stock, whatever ACTUAL_STOCK_FROM_3PL says
// (the movements are still written). The order status import uses it: Actual only changes through the 3PL inventory import.
func keepActualStock(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepActualKey{}, true)
}

// adjustActualTx applies a movement-driven change to Actual Stock, or does nothing when the 3PL
// import owns Actual (or the request asked to keep it, see keepActualStock).
func adjustActualTx(ctx context.Context, tx pgx.Tx, variantID, delta int) error {
	if actualFrom3PL() || ctx.Value(keepActualKey{}) != nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE stock_buckets SET available_stock = available_stock + $1 WHERE variant_id=$2`, delta, variantID)
	return err
}
