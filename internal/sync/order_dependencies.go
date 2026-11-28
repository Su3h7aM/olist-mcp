package sync

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

var dependencyDetails = map[string]string{
	replica.Contacts.Name: replica.GetContact,
	replica.Products.Name: replica.GetProduct,
	"deposito":            "ObterDepositoAction",
	"forma_envio":         "ObterFormaEnvioAction",
	"forma_recebimento":   "ObterFormaRecebimentoAction",
	"forma_pagamento":     "ObterFormaPagamentoAction",
	"intermediador":       "ObterIntermediadorAction",
	"lista_preco":         "ObterListaDePrecosAction",
	"nota_fiscal":         "ObterNotaFiscalAction",
}

type observation struct {
	resource string
	revision int64
	body     []byte
}

func (s *cycle) loadDependencies(ctx context.Context, account string, dependencies []replica.Dependency) ([]observation, error) {
	var records []observation
	for _, dep := range dependencies {
		operation := dependencyDetails[dep.Resource]
		if operation == "" {
			continue
		}
		loaded, err := replica.ReferenceLoaded(ctx, s.pool, account, dep)
		if err != nil {
			return nil, err
		}
		if loaded {
			continue
		}
		record, err := s.reference(ctx, account, dep, operation)
		if err != nil {
			return nil, err
		}
		if record != nil {
			records = append(records, *record)
		}
	}
	return records, nil
}

func (s *cycle) reference(ctx context.Context, account string, dep replica.Dependency, operation string) (*observation, error) {
	revision, err := replica.ReserveOrderRevision(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	res, err := s.read(ctx, account, operation, dep.ID, nil)
	if err != nil {
		return nil, err
	}
	switch res.Status {
	case http.StatusForbidden, http.StatusNotFound:
		// An order grant from Olist can expose an embedded ref without letting the
		// Gateway open the referenced resource on its own.
		return nil, nil
	case http.StatusOK:
		if replica.ReferenceID(res.Body) != dep.ID {
			return nil, fmt.Errorf("%s detail has the wrong ID", dep.Resource)
		}
		return &observation{dep.Resource, revision, res.Body}, nil
	default:
		return nil, fmt.Errorf("%s detail status %d", dep.Resource, res.Status)
	}
}
