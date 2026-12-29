package library

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// stageObservation 经生产的编码与写入入口暂存一条观察；每次调用独立判断封面归属。
func stageObservation(ctx context.Context, database ingest.Execer, scanID, rootID string, observation ingest.SourceObservation) error {
	staged, err := encodeStagedObservation(rootID, observation)
	if err != nil {
		return err
	}
	return ingest.NewObservationStager(scanID, rootID).Write(ctx, database, staged)
}
