package fieldlayers

import "context"

func applyExternalOrder(ctx context.Context, q queryer, objects map[objectKey]*fieldObject) error {
	rows, err := q.QueryContext(ctx, `SELECT source FROM curation_identification_order ORDER BY priority`)
	if err != nil {
		return err
	}
	order, err := readIDs(rows)
	if err != nil {
		return err
	}
	for _, obj := range objects {
		obj.ExternalOrder = order
	}
	return nil
}
