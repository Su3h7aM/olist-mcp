package replica

import "context"

// PublishedListTable holds the summaries and positions served by the HTTP mirror.
const PublishedListTable = "replica.list_items"

// ConfirmListWrite keeps reads on Olist until the publication covers the write.
func (r Resource) ConfirmListWrite(ctx context.Context, tx Tx, account string, id, revision int64) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage AS c (account_id,resource,pending_list_writes)
 SELECT $1,table_name,jsonb_build_object($3::bigint,$4::bigint) FROM replica.list_source WHERE table_name=$2
 AND NOT EXISTS (SELECT FROM `+PublishedListTable+` WHERE account_id=$1 AND table_name=$2 AND olist_id=$3 AND list_revision>=$4)
 ON CONFLICT (account_id,resource) DO UPDATE SET pending_list_writes=c.pending_list_writes || excluded.pending_list_writes
 WHERE COALESCE((c.pending_list_writes->>($3::bigint)::text)::bigint,0)<$4`, account, r.Name, id, revision)
	return err
}

// mergeListPage applies positive observations without changing established
// positions or renewing freshness.
// The caller holds the account lock and has already stored the accepted rows.
func (r Resource) mergeListPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64) error {
	if scan != 0 || len(page.Items) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `WITH merged AS (INSERT INTO `+PublishedListTable+` AS served (account_id, table_name, olist_id, list_item, list_revision)
 SELECT p.account_id, $2, p.olist_id, p.list_item, p.list_revision FROM `+r.Table()+` p
 JOIN replica_coverage c ON c.account_id=p.account_id AND c.resource=$2
 JOIN replica.list_source m ON m.table_name=c.resource
 WHERE p.account_id=$1 AND p.olist_id=ANY($3) AND p.list_revision=$4 AND p.deleted_at IS NULL
 AND p.list_revision > c.list_revision
 ON CONFLICT (account_id, table_name, olist_id) DO UPDATE SET list_item=excluded.list_item, list_revision=excluded.list_revision
 WHERE served.list_revision < excluded.list_revision RETURNING olist_id,list_revision)
 UPDATE replica_coverage c SET pending_list_writes=c.pending_list_writes - ARRAY(
  SELECT olist_id::text FROM merged WHERE (c.pending_list_writes->>olist_id::text)::bigint <= list_revision)
 WHERE c.account_id=$1 AND c.resource=$2 AND c.pending_list_writes<>'{}'`, account, r.Name, page.IDs(), revision)
	return err
}

// Rows that a later partial observation added stay eligible until a subsequent
// sweep can reconcile them. The normal replica stores the newest accepted
// summary, including when a partial observation overlapped this sweep.
func (r Resource) publishListItems(ctx context.Context, tx Tx, account string, revision int64, retained []int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM `+PublishedListTable+` served
 WHERE account_id=$1 AND table_name=$2 AND list_revision <= $3
 AND NOT EXISTS (SELECT FROM `+r.Table()+` p WHERE p.account_id=$1 AND p.olist_id=served.olist_id
  AND (p.scan_revision=$3 OR p.olist_id=ANY($4)) AND p.deleted_at IS NULL)`, account, r.Name, revision, retained); err != nil {
		return err
	}
	// A newer partial observation can retain a row without supplying its position
	// in this sweep. Exclude its old position from learning the new order.
	if _, err := tx.Exec(ctx, `UPDATE `+PublishedListTable+` served SET list_position=NULL
 WHERE account_id=$1 AND table_name=$2 AND list_revision>$3 AND list_position IS NOT NULL
 AND NOT EXISTS (SELECT FROM `+r.Table()+` p WHERE p.account_id=$1 AND p.olist_id=served.olist_id
  AND p.scan_revision=$3 AND p.deleted_at IS NULL)`, account, r.Name, revision); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO `+PublishedListTable+` AS served (account_id, table_name, olist_id, list_item, list_revision, list_position)
 SELECT account_id, $2, olist_id, list_item, COALESCE(list_revision,$3),
  CASE WHEN scan_revision=$3 THEN list_position END FROM `+r.Table()+`
 WHERE account_id=$1 AND (scan_revision=$3 OR olist_id=ANY($4)) AND deleted_at IS NULL AND list_item IS NOT NULL
 AND EXISTS (SELECT FROM replica.list_source WHERE table_name=$2)
 ON CONFLICT (account_id, table_name, olist_id) DO UPDATE
 SET list_item=excluded.list_item, list_revision=excluded.list_revision, list_position=excluded.list_position
 WHERE (served.list_item, served.list_revision, served.list_position)
 IS DISTINCT FROM (excluded.list_item, excluded.list_revision, excluded.list_position)`, account, r.Name, revision, retained)
	return err
}
