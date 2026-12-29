package ingest

import "context"

// StageObservation 经生产的编码与写入入口暂存一条观察；每次调用独立判断封面归属。
func StageObservation(ctx context.Context, database Execer, scanID, rootID string, observation SourceObservation) error {
	staged, err := EncodeObservation(rootID, observation)
	if err != nil {
		return err
	}
	return NewObservationStager(scanID, rootID).Write(ctx, database, staged)
}
