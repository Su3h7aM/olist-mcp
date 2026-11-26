package replicaread

import (
	"context"
	"fmt"
)

func init() {
	register("depositos", projection{list: projectDeposit, detail: projectDeposit})
	register("servicos", projection{list: projectService, detail: projectService})
	register("crm/estagios", projection{list: projectStage, detail: projectStage})
	register("categorias/todas", projection{list: projectCategoryList, detail: projectCategoryDetail})
}

func projectDeposit(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{"id": nil, "descricao": nil, "tipo": nil, "desconsideraSaldo": nil, "padrao": nil, "possuiReserva": nil}
	putInt(out, row, "id", "id")
	putText(out, row, "descricao", "descricao")
	putText(out, row, "tipo", "tipo")
	putFlag(out, row, "desconsidera_saldo", "desconsideraSaldo")
	putFlag(out, row, "padrao", "padrao")
	putFlag(out, row, "possui_reserva", "possuiReserva")
	return out, nil
}

func projectService(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{"id": nil, "nome": nil, "codigo": nil, "preco": nil, "situacao": nil, "descricaoComplementar": nil, "observacoes": nil, "unidade": nil, "tipoItemSped": nil, "nbs": nil, "codigoListaServicos": nil}
	putInt(out, row, "id", "id")
	putText(out, row, "nome", "nome")
	putText(out, row, "codigo", "codigo")
	// The replica stores cents; the documented preco is a number in reais.
	putMoney(out, row, "preco_cents", "preco")
	putText(out, row, "situacao", "situacao")
	putText(out, row, "descricao_complementar", "descricaoComplementar")
	putText(out, row, "observacoes", "observacoes")
	putText(out, row, "unidade", "unidade")
	putText(out, row, "tipo_item_sped", "tipoItemSped")
	putText(out, row, "nbs", "nbs")
	putText(out, row, "codigo_lista_servicos", "codigoListaServicos")
	return out, nil
}

func projectStage(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{"id": nil, "descricao": nil, "ordem": nil}
	putInt(out, row, "id", "id")
	putText(out, row, "descricao", "descricao")
	putInt(out, row, "ordem", "ordem")
	return out, nil
}

func projectCategoryList(ctx context.Context, reader *Reader, account string, row map[string]any) (map[string]any, error) {
	return projectCategory(ctx, reader, account, row, false)
}
func projectCategoryDetail(ctx context.Context, reader *Reader, account string, row map[string]any) (map[string]any, error) {
	return projectCategory(ctx, reader, account, row, true)
}

func projectCategory(ctx context.Context, reader *Reader, account string, row map[string]any, detail bool) (map[string]any, error) {
	records, err := queryChildRows(ctx, reader.database, "SELECT id, descricao, parent_id FROM categories WHERE account_id = ? ORDER BY id", account)
	if err != nil {
		return nil, err
	}
	byID := map[int64]map[string]any{}
	children := map[int64][]int64{}
	for _, record := range records {
		id, ok := intColumn(record, "id")
		if !ok {
			continue
		}
		byID[id] = record
		if parent, ok := intColumn(record, "parent_id"); ok {
			children[parent] = append(children[parent], id)
		}
	}
	id, ok := intColumn(row, "id")
	if !ok {
		return nil, fmt.Errorf("replicaread: category without id")
	}
	var tree func(int64, map[int64]bool) (map[string]any, error)
	tree = func(id int64, path map[int64]bool) (map[string]any, error) {
		if path[id] {
			return nil, fmt.Errorf("replicaread: category cycle at %d", id)
		}
		path[id] = true
		defer delete(path, id)
		out := map[string]any{"id": nil, "descricao": nil}
		putInt(out, byID[id], "id", "id")
		putText(out, byID[id], "descricao", "descricao")
		entries := []any{}
		for _, child := range children[id] {
			entry, err := tree(child, path)
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry)
		}
		out["filhas"] = entries
		return out, nil
	}
	out, err := tree(id, map[int64]bool{})
	if err != nil {
		return nil, err
	}
	if detail {
		out["categoriaPai"] = nil
		if parent, ok := intColumn(row, "parent_id"); ok {
			obj := map[string]any{"id": parent, "descricao": nil}
			// categoriaPai is a documented embedded object, not an ID-only field.
			if record := byID[parent]; record != nil {
				putText(obj, record, "descricao", "descricao")
			}
			out["categoriaPai"] = obj
		}
	}
	return out, nil
}
