package replica

import "context"

var ErrOrderSweepChanged = ErrSweepChanged

func StartOrderSweep(ctx context.Context, tx OrderTx, account string, revision int64, replace bool) (bool, error) {
	return Orders.StartSweep(ctx, tx, account, revision, replace)
}

func CompleteOrderSweep(ctx context.Context, tx OrderTx, account string, revision, total int64, reconcile bool) error {
	return Orders.CompleteSweep(ctx, tx, account, revision, total, reconcile)
}
