package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

func WriteReferencePriceList(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "price_lists", refListMapPriceList, item, now)
}

func WriteReferencePaymentMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "payment_methods", refListMapPaymentMethod, item, now)
}

func WriteReferenceReceiptMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "receipt_methods", refListMapReceiptMethod, item, now)
}

func WriteReferenceShippingMethod(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "shipping_methods", refListMapShippingMethod, item, now)
}

func WriteReferenceIntermediary(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "intermediaries", refListMapIntermediary, item, now)
}

func WriteReferenceRevenueCategory(ctx context.Context, db *sql.DB, accountID string, item json.RawMessage, now time.Time) (Result, error) {
	return refListWriteItem(ctx, db, accountID, "revenue_expense_categories", refListMapRevenueCategory, item, now)
}
