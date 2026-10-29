package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type shipmentField struct {
	key, column, kind, table string
	detail                   bool
	allowed                  map[int64]bool
}
type shipmentRow struct {
	id       int64
	values   map[string]any
	stubs    []Stub
	children []map[string]any
	refs     []shipmentReference
}
type shipmentReference struct {
	table, column, path string
	id                  int64
	values              map[string]any
}

var shipmentSeparationFields = []shipmentField{
	{"dataCriacao", "data_criacao", "time", "", false, nil}, {"dataCheckout", "data_checkout", "time", "", false, nil}, {"dataEmissao", "data_emissao", "time", "", false, nil}, {"dataSeparacao", "data_separacao", "time", "", false, nil},
	{"situacao", "situacao", "int", "", false, map[int64]bool{1: true, 2: true, 3: true, 4: true}}, {"situacaoCheckout", "situacao_checkout", "int", "", true, map[int64]bool{1: true, 2: true}}, {"situacaoOrigem", "situacao_origem", "int", "", true, nil},
	{"cliente", "cliente_id", "ref", "contacts", false, nil}, {"ecommerce", "ecommerce_id", "ref", "sales_channels", false, nil}, {"formaEnvio", "forma_envio_id", "ref", "shipping_methods", false, nil}, {"formaFrete", "forma_frete", "string", "", true, nil},
	{"objOrigem", "obj_origem", "string", "", true, nil}, {"objOrigemVinc", "obj_origem_vinc", "string", "", false, nil}, {"idOrigemVinc", "id_origem_vinc", "int", "", false, nil}, {"idUsuarioEmbalador", "usuario_embalador_id", "directref", "users", true, nil}, {"volumes", "volumes", "string", "", true, nil},
}
var shipmentGroupFields = []shipmentField{{"identificacao", "identificacao", "string", "", false, nil}, {"data", "data", "time", "", false, nil}, {"formaEnvio", "forma_envio_id", "ref", "shipping_methods", false, nil}, {"quantidadeObjetos", "quantidade_objetos", "int", "", false, nil}}
var shipmentInvoiceFields = []shipmentField{{"id", "nota_id", "directref", "invoices", false, nil}, {"numero", "nota_numero", "int", "", false, nil}, {"dataEmissao", "nota_data_emissao", "time", "", false, nil}, {"situacao", "nota_situacao", "int", "", false, map[int64]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true}}}
var shipmentOrderFields = []shipmentField{{"id", "venda_id", "directref", "orders", false, nil}, {"numero", "venda_numero", "int", "", false, nil}, {"data", "venda_data", "time", "", false, nil}, {"situacao", "venda_situacao", "int", "", false, map[int64]bool{0: true, 1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 8: true, 9: true, 10: true}}}
var shipmentItemFields = []shipmentField{{"data", "data", "time", "", false, nil}, {"dataEmissao", "data_emissao", "time", "", false, nil}, {"situacao", "situacao", "string", "", false, nil}, {"tipoObjeto", "tipo_objeto", "string", "", false, nil}, {"idObjeto", "id_objeto", "int", "", false, nil}, {"destinatario", "destinatario_id", "ref", "contacts", false, nil}, {"notaFiscal", "nota_id", "ref", "invoices", false, nil}, {"venda", "venda_id", "ref", "orders", false, nil}}
var shipmentLogisticsFields = []shipmentField{{"codigoRastreio", "logistica_codigo_rastreio", "string", "", false, nil}, {"urlRastreio", "logistica_url_rastreio", "string", "", false, nil}, {"valorDeclarado", "logistica_valor_declarado_cents", "money", "", false, nil}, {"possuiAvisoRecebimento", "logistica_possui_aviso_recebimento", "bool", "", false, nil}, {"possuiValorDeclarado", "logistica_possui_valor_declarado", "bool", "", false, nil}, {"transportador", "logistica_transportador_id", "ref", "carriers", false, nil}, {"formaFrete", "logistica_forma_frete_id", "ref", "freight_methods", false, nil}}
var shipmentVolumeFields = []shipmentField{{"altura", "volume_altura", "qty", "", false, nil}, {"comprimento", "volume_comprimento", "qty", "", false, nil}, {"diametro", "volume_diametro", "qty", "", false, nil}, {"largura", "volume_largura", "qty", "", false, nil}, {"pesoBruto", "volume_peso_bruto", "qty", "", false, nil}, {"quantidadeVolumes", "volume_quantidade_volumes", "int", "", false, nil}}
var shipmentPackagingFields = []shipmentField{{"id", "volume_embalagem_id", "int", "", false, nil}, {"tipo", "volume_embalagem_tipo", "int", "", false, map[int64]bool{0: true, 1: true, 2: true, 3: true}}, {"descricao", "volume_embalagem_descricao", "string", "", false, nil}}
var shipmentSeparationItemFields = []shipmentField{{"produto", "product_id", "ref", "products", false, nil}, {"quantidade", "quantidade", "qty", "", false, nil}, {"infoAdicional", "info_adicional", "string", "", false, nil}, {"localizacao", "localizacao", "string", "", false, nil}, {"unidade", "unidade", "string", "", false, nil}}

func shipmentFields(object rawObj, fields []shipmentField, prefix string, detail bool, row *shipmentRow, values map[string]any, result *Result) error {
	for _, field := range fields {
		if field.detail && !detail {
			continue
		}
		raw, present := object[field.key]
		if !present && field.kind != "money" {
			continue
		}
		if field.kind == "money" {
			if !present || isNull(raw) {
				result.add(prefix + field.key)
				values[field.column] = nil
				continue
			}
		}
		switch field.kind {
		case "string":
			value, valid := optString(object, result, prefix, field.key)
			if valid {
				values[field.column] = value
			}
		case "time":
			value, valid := optTime(object, result, prefix, field.key)
			if valid {
				values[field.column] = value
			}
		case "qty":
			value, valid := optQty(object, result, prefix, field.key)
			if valid {
				values[field.column] = value
			}
		case "money":
			value, valid := optMoney(object, result, prefix, field.key)
			if !valid {
				result.add(prefix + field.key)
			}
			values[field.column] = value
		case "bool":
			value, valid := optBool(object, result, prefix, field.key)
			if valid {
				values[field.column] = value
			}
		case "int", "directref", "ref":
			source := object
			key := field.key
			nestedPrefix := prefix
			if field.kind == "ref" {
				var valid bool
				source, valid = optObj(object, result, prefix, field.key)
				if !valid {
					continue
				}
				key = "id"
				nestedPrefix = prefix + field.key + "."
			}
			value, valid := optInt(source, result, nestedPrefix, key)
			if !valid {
				continue
			}
			if field.allowed != nil {
				if err := checkIntEnum(prefix+field.key, *value, field.allowed); err != nil {
					return err
				}
			}
			if field.table != "" {
				if _, allowed := stubTextCols[field.table]; allowed {
					row.stubs = append(row.stubs, Stub{Table: field.table, ID: *value})
				} else {
					row.refs = append(row.refs, shipmentReference{table: field.table, column: field.column, path: prefix + field.key, id: *value, values: values})
					continue
				}
			}
			values[field.column] = value
		}
	}
	return nil
}
func shipmentNested(object rawObj, key string, fields []shipmentField, prefix string, detail bool, row *shipmentRow, values map[string]any, result *Result) error {
	nested, valid := optObj(object, result, prefix, key)
	if !valid {
		return nil
	}
	return shipmentFields(nested, fields, prefix+key+".", detail, row, values, result)
}
func shipmentMap(raw json.RawMessage, separation, detail bool) (*shipmentRow, Result, error) {
	var result Result
	object, err := asObject(raw)
	if err != nil {
		return nil, result, err
	}
	identifier, valid := optID(object, &result, "", "id")
	if !valid {
		return nil, result, fmt.Errorf("replicaingest: shipment id required")
	}
	row := &shipmentRow{id: *identifier, values: map[string]any{}}
	fields := shipmentGroupFields
	if separation {
		fields = shipmentSeparationFields
	}
	if err = shipmentFields(object, fields, "", detail, row, row.values, &result); err != nil {
		return nil, result, err
	}
	if separation {
		if err = shipmentNested(object, "notaFiscal", shipmentInvoiceFields, "", detail, row, row.values, &result); err != nil {
			return nil, result, err
		}
		if err = shipmentNested(object, "venda", shipmentOrderFields, "", detail, row, row.values, &result); err != nil {
			return nil, result, err
		}
	}
	known := map[string]bool{"id": true}
	for _, field := range fields {
		if !field.detail || detail {
			known[field.key] = true
		}
	}
	if separation {
		known["notaFiscal"] = true
		known["venda"] = true
	}
	childKey := "expedicoes"
	if separation {
		childKey = "itens"
	}
	if detail {
		known[childKey] = true
	}
	for _, key := range unknownTop(object, known) {
		result.add(key)
	}
	if detail {
		items, _ := optArray(object, &result, "", childKey)
		for position, item := range items {
			child, childErr := asObject(item)
			if childErr != nil {
				result.add(childKey)
				continue
			}
			values := map[string]any{}
			childFields := shipmentItemFields
			if separation {
				childFields = shipmentSeparationItemFields
				values["position"] = position
			} else {
				childID, childValid := optID(child, &result, childKey+"[].", "id")
				if !childValid {
					result.add(childKey + "[].id")
					continue
				}
				values["expedition_id"] = childID
			}
			if err = shipmentFields(child, childFields, childKey+"[].", true, row, values, &result); err != nil {
				return nil, result, err
			}
			if !separation {
				if err = shipmentNested(child, "logistica", shipmentLogisticsFields, childKey+"[].", true, row, values, &result); err != nil {
					return nil, result, err
				}
				volume, hasVolume := optObj(child, &result, childKey+"[].", "volume")
				if hasVolume {
					if err = shipmentFields(volume, shipmentVolumeFields, childKey+"[].volume.", true, row, values, &result); err != nil {
						return nil, result, err
					}
					if err = shipmentNested(volume, "embalagem", shipmentPackagingFields, childKey+"[].volume.", true, row, values, &result); err != nil {
						return nil, result, err
					}
				}
			}
			row.children = append(row.children, values)
		}
	}
	return row, result.finish(), nil
}
func shipmentInsert(ctx context.Context, tx *sql.Tx, table string, values map[string]any, update bool) error {
	columns := make([]string, 0, len(values))
	for column := range values {
		columns = append(columns, column)
	}
	sort.Strings(columns)
	placeholders := make([]string, len(columns))
	args := make([]any, len(columns))
	sets := []string{}
	for index, column := range columns {
		placeholders[index] = "?"
		args[index] = values[column]
		if column != "account_id" && column != "id" {
			sets = append(sets, column+"=excluded."+column)
		}
	}
	query := "INSERT INTO " + table + "(" + strings.Join(columns, ",") + ") VALUES(" + strings.Join(placeholders, ",") + ")"
	if update {
		query += " ON CONFLICT(account_id,id) DO UPDATE SET " + strings.Join(sets, ",")
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("replicaingest: write %s: %w", table, err)
	}
	return nil
}
func shipmentWrite(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time, separation, detail bool) (Result, error) {
	if accountID == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	row, result, err := shipmentMap(raw, separation, detail)
	if err != nil {
		return result, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	timestamp := nowText(now)
	if err = ensureStubs(ctx, tx, accountID, row.stubs, timestamp); err != nil {
		return result, err
	}
	for _, reference := range row.refs {
		var exists int
		err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+reference.table+" WHERE account_id = ? AND id = ?", accountID, reference.id).Scan(&exists)
		if err != nil {
			return result, fmt.Errorf("replicaingest: check reference: %w", err)
		}
		if exists == 0 {
			result.add(reference.path)
		} else {
			reference.values[reference.column] = reference.id
		}
	}
	result = result.finish()
	table := "shipment_groups"
	childTable := "shipment_items"
	parentColumn := "group_id"
	if separation {
		table = "separations"
		childTable = "separation_items"
		parentColumn = "separation_id"
	}
	row.values["account_id"] = accountID
	row.values["id"] = row.id
	row.values["synced_at"] = timestamp
	row.values["is_stub"] = 0
	if detail {
		row.values["detail_state"] = "detail"
		row.values["detail_synced_at"] = timestamp
	} else {
		row.values["list_seen_at"] = timestamp
	}
	if err = shipmentInsert(ctx, tx, table, row.values, true); err != nil {
		return result, err
	}
	if detail {
		if err = deleteChildren(ctx, tx, accountID, childTable, parentColumn, row.id); err != nil {
			return result, err
		}
		for _, child := range row.children {
			child["account_id"] = accountID
			child[parentColumn] = row.id
			if err = shipmentInsert(ctx, tx, childTable, child, false); err != nil {
				return result, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return result, fmt.Errorf("replicaingest: commit shipment: %w", err)
	}
	return result, nil
}

// WriteShipmentSeparationList writes one separation list record.
func WriteShipmentSeparationList(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return shipmentWrite(ctx, db, accountID, raw, now, true, false)
}

// WriteShipmentSeparationDetail writes one separation detail record.
func WriteShipmentSeparationDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return shipmentWrite(ctx, db, accountID, raw, now, true, true)
}

// WriteShipmentGroupList writes one shipment group list record.
func WriteShipmentGroupList(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return shipmentWrite(ctx, db, accountID, raw, now, false, false)
}

// WriteShipmentGroupDetail writes one shipment group detail record.
func WriteShipmentGroupDetail(ctx context.Context, db *sql.DB, accountID string, raw json.RawMessage, now time.Time) (Result, error) {
	return shipmentWrite(ctx, db, accountID, raw, now, false, true)
}
