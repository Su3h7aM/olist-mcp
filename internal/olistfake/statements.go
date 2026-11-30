package olistfake

import (
	"maps"
	"net/http"
	"strings"
	"time"
)

func (s *Server) addStatementMovement(statementID int64, statement object) {
	// The upload is fictional. Give each statement one fixed movement so that
	// subsequent reconciliation requests can use a valid statement and ID.
	date := time.Now().Format(time.DateOnly)
	statement["arquivo"], statement["data"] = "sandbox.ofx", date
	if id := asID(statement["idConta"]); id > 0 {
		statement["conta"] = object{"id": id}
	}
	s.nextID++
	movement := object{"id": s.nextID, "data": date, "historico": "Sandbox movement", "valor": 42, "tipo": "C", "situacao": 0}
	path := recordPath("/extratos-bancarios", statementID) + "/movimentacoes"
	s.seed.Records[recordPath(path, s.nextID)] = movement
	statement["movimentacoes"] = []object{movement}
}

func (s *Server) changeMovement(path string, op operation, patch object) response {
	row := s.seed.Records[path]
	if !strings.HasSuffix(parentPath(path), "/movimentacoes") || row == nil {
		return problem(http.StatusNotFound, "statement movement not in seed")
	}
	var cashID int64
	switch op.ID {
	case "IgnorarMovimentacaoExtratoBancarioAction":
		row["situacao"] = 1
	case "DesfazerIgnorarMovimentacaoExtratoBancarioAction":
		row["situacao"] = 0
	case "IncluirLancamentoMovimentacaoExtratoBancarioAction":
		entry := object{"data": row["data"], "valor": row["valor"], "tipo": row["tipo"]}
		for _, field := range []string{"historico", "contato", "categoria"} {
			if value := patch[field]; value != nil {
				entry[field] = value
			}
		}
		cashID = s.create("/caixa", entry)
		row["situacao"], row["lancamentoCaixa"] = 2, object{"id": cashID}
	case "VincularContaMovimentacaoExtratoBancarioAction":
		row["situacao"] = 3
	case "EstornarLancamentoMovimentacaoExtratoBancarioAction":
		if cashID := asID(field(row, "lancamentoCaixa.id")); cashID > 0 {
			s.remove(recordPath("/caixa", cashID))
		}
		delete(row, "lancamentoCaixa")
		row["situacao"] = 0
	default:
		return problem(http.StatusNotImplemented, "unknown statement movement action")
	}
	s.embedMovement(path, row)
	if op.ID == "VincularContaMovimentacaoExtratoBancarioAction" {
		return result(op.status, object{"situacao": row["situacao"]})
	}
	return s.writeResponse(op, cashID)
}

func (s *Server) embedMovement(path string, movement object) {
	statement := s.seed.Records[parentPath(parentPath(path))]
	// The seed decodes the parent and its child separately. Replace the
	// parent's copy by ID, for both the decoded seed and in-memory fixtures.
	for _, entry := range objectRows(statement["movimentacoes"]) {
		if asID(entry["id"]) == asID(movement["id"]) {
			for key := range entry {
				if _, exists := movement[key]; !exists {
					delete(entry, key)
				}
			}
			maps.Copy(entry, movement)
			return
		}
	}
}

func objectRows(value any) []object {
	switch rows := value.(type) {
	case []object:
		return rows
	case []any:
		result := make([]object, 0, len(rows))
		for _, value := range rows {
			if row, ok := value.(object); ok {
				result = append(result, row)
			}
		}
		return result
	default:
		return nil
	}
}
