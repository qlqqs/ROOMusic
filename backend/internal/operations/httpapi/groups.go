package httpapi

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type operationGroup struct {
	BatchID             *string                   `json:"batch_id"`
	ReleaseID           *string                   `json:"release_id"`
	Item                *operationItem            `json:"item"`
	CreatedAt           time.Time                 `json:"created_at"`
	EarliestAt          time.Time                 `json:"earliest_at"`
	Actor               actorItem                 `json:"actor"`
	Origin              json.RawMessage           `json:"origin"`
	Type                string                    `json:"type"`
	Types               []operationTypeCount      `json:"types"`
	Count               int                       `json:"count"`
	FieldSummary        []operations.FieldSummary `json:"field_summary"`
	Revertable          bool                      `json:"revertable"`
	NotRevertibleReason *string                   `json:"not_revertible_reason"`
}

type operationTypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

func (handlers *Handlers) listOperationGroups(w http.ResponseWriter, r *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(w, r); !ok {
		return
	}
	limit := apicontract.DefaultOperationGroupLimit
	if values, supplied := r.URL.Query()["limit"]; supplied {
		var err error
		limit, err = strconv.Atoi(values[0])
		if len(values) != 1 || err != nil || limit < 1 || limit > apicontract.MaxOperationGroupLimit {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_input", i18n.T("每页须为 1 至 50 条。", "The page size must be between 1 and 50 items."))
			return
		}
	}
	var params operations.ListParams
	if !parseAlbumTargets(w, r, &params) {
		return
	}
	ctx := r.Context()
	page, err := operations.ListGroups(ctx, handlers.database, params, limit)
	if err != nil {
		handlers.writeListError(w, r, err)
		return
	}
	var records []operations.Record
	var actorIDs []string
	for _, group := range page.Groups {
		records = append(records, group...)
		actorIDs = append(actorIDs, group[0].ActorID)
	}
	descriptions, err := handlers.describeOperations(ctx, records)
	if err != nil {
		handlers.writeListError(w, r, err)
		return
	}
	names, err := handlers.guard.Usernames(ctx, actorIDs)
	if err != nil {
		handlers.writeListError(w, r, err)
		return
	}
	items := make([]operationGroup, 0, len(page.Groups))
	for _, group := range page.Groups {
		latest := group[0]
		item := operationGroup{
			BatchID: latest.BatchID, CreatedAt: latest.CreatedAt, EarliestAt: group[len(group)-1].CreatedAt,
			Actor: actorItem{ID: latest.ActorID, Username: names[latest.ActorID]}, Origin: latest.Origin,
			Type: latest.Type, Count: len(group),
		}
		if latest.TargetType == operations.TargetRelease {
			item.ReleaseID = &latest.TargetID
		}
		if len(group) == 1 {
			single := describeOperation(latest, descriptions[latest.ID], item.Actor.Username)
			item.Item = &single
		}
		allReverted := true
		typeCounts := make(map[string]int)
		for _, record := range group {
			typeCounts[record.Type]++
			item.Revertable = item.Revertable || canRevert(record, descriptions[record.ID])
			allReverted = allReverted && record.RevertedByID != ""
		}
		if len(typeCounts) > 1 {
			item.Type = "mixed"
		}
		item.Types = make([]operationTypeCount, 0, len(typeCounts))
		for kind, count := range typeCounts {
			item.Types = append(item.Types, operationTypeCount{Type: kind, Count: count})
		}
		slices.SortFunc(item.Types, func(a, b operationTypeCount) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Type, b.Type))
		})
		if !item.Revertable {
			reason := i18n.T("当前无法撤销", "Undo is currently unavailable.")
			switch {
			case item.Type == operations.TypeRevert:
				reason = i18n.T("已完成", "Completed")
			case allReverted:
				reason = i18n.T("已撤销", "Undone")
			}
			detail := reason.In(i18n.FromContext(ctx))
			item.NotRevertibleReason = &detail
		}
		item.FieldSummary, err = operations.SummarizeFields(group, descriptions)
		if err != nil {
			handlers.writeListError(w, r, err)
			return
		}
		items = append(items, item)
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total})
}
