package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteProductAttachments replaces product attachment metadata, not file bodies.
func WriteProductAttachments(ctx context.Context, db *sql.DB, account string, productID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" || productID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and product id required")
	}
	var list []struct {
		ID      *int64  `json:"id"`
		URL     *string `json:"url"`
		Externo *bool   `json:"externo"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return Result{}, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "products", ID: productID}}, nowText(now)); err != nil {
		return Result{}, err
	}
	if err = deleteChildren(ctx, tx, account, "product_attachments", "product_id", productID); err != nil {
		return Result{}, err
	}
	for _, v := range list {
		if v.ID == nil || *v.ID <= 0 {
			return Result{}, fmt.Errorf("replicaingest: attachment id required")
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO product_attachments(account_id,product_id,attachment_id,url,externo) VALUES(?,?,?,?,?)`, account, productID, v.ID, v.URL, v.Externo); err != nil {
			return Result{}, err
		}
	}
	return Result{}, tx.Commit()
}

// WriteProductTags replaces the product's tag links from the documented object.
func WriteProductTags(ctx context.Context, db *sql.DB, account string, productID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" || productID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and product id required")
	}
	var response struct {
		ID     *int64  `json:"id"`
		Codigo *string `json:"codigo"`
		Nome   *string `json:"nome"`
		Tags   []struct {
			ID        *int64  `json:"id"`
			Nome      *string `json:"nome"`
			GroupID   *int64  `json:"idGrupoTag"`
			GroupName *string `json:"nomeGrupoTag"`
		} `json:"tags"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return Result{}, err
	}
	if response.ID != nil && *response.ID != productID {
		return Result{}, fmt.Errorf("replicaingest: product tag id mismatch")
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	texts := map[string]string{}
	if response.Codigo != nil {
		texts["sku"] = *response.Codigo
	}
	if response.Nome != nil {
		texts["descricao"] = *response.Nome
	}
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "products", ID: productID, Texts: texts}}, nowText(now)); err != nil {
		return Result{}, err
	}
	if err = deleteChildren(ctx, tx, account, "product_tags", "product_id", productID); err != nil {
		return Result{}, err
	}
	for _, v := range response.Tags {
		if v.ID == nil || *v.ID <= 0 {
			return Result{}, fmt.Errorf("replicaingest: tag id required")
		}
		n := map[string]string{}
		if v.Nome != nil {
			n["nome"] = *v.Nome
		}
		stubs := []Stub{{Table: "tags", ID: *v.ID, Texts: n}}
		if v.GroupID != nil {
			if *v.GroupID <= 0 {
				return Result{}, fmt.Errorf("replicaingest: tag group id invalid")
			}
			group := map[string]string{}
			if v.GroupName != nil {
				group["nome"] = *v.GroupName
			}
			stubs = append(stubs, Stub{Table: "tag_groups", ID: *v.GroupID, Texts: group})
		}
		if err = ensureStubs(ctx, tx, account, stubs, nowText(now)); err != nil {
			return Result{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO product_tags(account_id,product_id,tag_id,tag_nome,tag_group_id,tag_group_nome) VALUES(?,?,?,?,?,?)`, account, productID, v.ID, v.Nome, v.GroupID, v.GroupName); err != nil {
			return Result{}, err
		}
	}
	return Result{}, tx.Commit()
}
