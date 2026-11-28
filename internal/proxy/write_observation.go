package proxy

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

func (h *Handler) refreshWrittenOrder(ctx context.Context, accountID string, id, revision int64, report *Report) {
	if h.replicaRecorder == nil || revision <= 0 {
		return
	}
	detail, failure := h.fetch(ctx, nil, accountID, olist.Request{Path: "/pedidos/" + strconv.FormatInt(id, 10)}, ratelimit.LaneReadThrough, report)
	if failure != nil || detail.Status != http.StatusOK {
		reportWriteReplicaFailure(report, nil)
		return
	}
	media, _, _ := mime.ParseMediaType(detail.Header.Get("Content-Type"))
	if media != "application/json" {
		reportWriteReplicaFailure(report, nil)
		return
	}
	if err := h.replicaRecorder.Record(ctx, accountID, replica.GetOrder, id, revision, nil, detail.Body); err != nil {
		reportWriteReplicaFailure(report, err)
	}
}

func reportWriteReplicaFailure(report *Report, err error) {
	if report.Code == "" {
		report.Code, report.Cause = "write_replica_pending", err
	}
}

func writtenOrderID(path, operation string, body []byte) int64 {
	if path == "/pedidos" || operation == "GerarVendaDoOrcamentoAction" {
		var response struct{ ID int64 }
		if json.Unmarshal(body, &response) == nil {
			return response.ID
		}
		return 0
	}
	resource, id := writePathID(path)
	if resource == "pedidos" {
		return id
	}
	return 0
}

func writePathID(path string) (string, int64) {
	resource, remainder, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	text, _, _ := strings.Cut(remainder, "/")
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return resource, 0
	}
	return resource, id
}

// lookupUncertainWrite records a read of a known target for operator review.
// Its existence or current state cannot establish whether this write ran.
func (h *Handler) lookupUncertainWrite(ctx context.Context, intent writes.Intent, report *Report) {
	resource, id := writePathID(intent.Path)
	if id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	path := "/" + resource + "/" + strconv.FormatInt(id, 10)
	observed, failure := h.fetch(ctx, nil, intent.AccountID, olist.Request{Path: path}, ratelimit.LaneReadThrough, report)
	if failure == nil {
		_ = h.writeLog.RecordLookup(ctx, intent.Key, observed.Status)
	}
}
