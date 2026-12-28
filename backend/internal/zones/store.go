// Package zones 拥有用户的设备、播放区与队列持久化。
package zones

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

// ErrNotFound 表示播放区或条目不存在，或不属于指定用户。
var ErrNotFound = errors.New("playback resource not found")

// StreamFormatCapability 是设备声明的一种可解码流格式。
type StreamFormatCapability struct {
	Codec         string `json:"codec"`
	MIMEType      string `json:"mime_type"`
	Lossless      bool   `json:"lossless"`
	MaxSampleRate *int   `json:"max_sample_rate"`
	MaxBitDepth   *int   `json:"max_bit_depth"`
}

// Capabilities 保存设备最近一次认领时声明的能力。
type Capabilities struct {
	StreamFormats []StreamFormatCapability `json:"stream_formats"`
	MaxChannels   int                      `json:"max_channels"`
	DSD           string                   `json:"dsd"`
	Exclusive     bool                     `json:"exclusive"`
	Volume        string                   `json:"volume"`
}

// PersistedDevice 不含在线状态、输出会话等仅属于运行时的字段。
type PersistedDevice struct {
	household                string
	sonosAirPlay             bool
	airplayRate, airplayBits int
	SyncDelayMS              int
	ExternalID               string
	MaxSampleRate            int
	VolumeDisplayOnly        bool
	DeviceID                 string
	Kind                     string
	Name                     string
	Capabilities             Capabilities
	Volume                   float64
	Muted                    bool
	CreatedAt                time.Time
	LastSeenAt               time.Time
}

// PersistedZone 保存播放区的持久状态；空 CurrentEntryID 表示未设置。
type PersistedZone struct {
	ZoneID          string
	DeviceID        string
	Queue           queue.State
	PositionSeconds float64
	PositionSavedAt time.Time
	LastPlayedAt    *time.Time
	Settings        PlaybackSettings
	Revision        int64
	QueueRevision   int64
}

// UserState 是同一快照内的设备与播放区，均按设备创建时间、设备 ID 升序排列。
type UserState struct {
	GroupMembers map[string][]string
	confirmed    map[string]bool
	Devices      []PersistedDevice
	Zones        []PersistedZone
}

// Store 将存储原语绑定到调用者的事务，不负责开始、提交或回滚事务。
// 调用者在播放区锁内组合条目写入与 UpdateZone；任一步失败必须回滚整个事务。
type Store struct {
	tx                 *sql.Tx
	checkQueueRevision bool
}

func NewStore(tx *sql.Tx) *Store { return &Store{tx: tx} }

// UpdateZone 写入播放区行的可变状态，不改设备归属或队列条目。
// before 是写入前的状态：队列版本用来防止并发目录移除提交后旧缓存覆盖新选曲，历史与随机袋只在相对它有变化时写。
// Queue.Entries 不参与此操作；条目变更须在同一事务内调用对应原语。
// 版本号及队列语义由调用者计算，本层不自行递增或验证当前项的归属。
func (s *Store) UpdateZone(ctx context.Context, userID string, before, zone PersistedZone) error {
	document, err := NewHeadroomDocument(zone.Settings.Headroom)
	if err != nil {
		return fmt.Errorf("encode playback headroom: %w", err)
	}
	headroom, err := document.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode playback headroom: %w", err)
	}
	sampleRateDocument, err := ParseSampleRateDocument([]byte(zone.Settings.SampleRate.canonical))
	if err != nil {
		return fmt.Errorf("encode playback sample rate: %w", err)
	}
	sampleRate, err := sampleRateDocument.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode playback sample rate: %w", err)
	}
	downmixDocument, err := ParseDownmixDocument([]byte(zone.Settings.Downmix.canonical))
	if err != nil {
		return fmt.Errorf("encode playback downmix: %w", err)
	}
	downmix, err := downmixDocument.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode playback downmix: %w", err)
	}
	peqDocument, err := ParsePEQDocument([]byte(zone.Settings.PEQ.canonical))
	if err != nil {
		return fmt.Errorf("encode playback peq: %w", err)
	}
	peq, err := peqDocument.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode playback peq: %w", err)
	}
	convolutionDocument, err := ParseConvolutionDocument([]byte(zone.Settings.Convolution.canonical))
	if err != nil {
		return fmt.Errorf("encode playback convolution: %w", err)
	}
	convolution, err := convolutionDocument.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode playback convolution: %w", err)
	}
	return s.writeZoneState(ctx, userID, before, zone,
		`, mode=$10, leveling=$11, crossfade=$12, crossfade_seconds=$13, gapless=$14, quality=$15,
		headroom=$16::jsonb, sample_rate=$17::jsonb, downmix=$18::jsonb, peq=$19::jsonb, convolution=$20::jsonb, last_played_at=$21, autoplay=$22`,
		zone.Queue.Mode, zone.Settings.Leveling, zone.Settings.Crossfade, zone.Settings.CrossfadeSeconds,
		zone.Settings.Gapless, zone.Settings.Quality, headroom, sampleRate, downmix, peq, convolution, zone.LastPlayedAt, zone.Settings.Autoplay)
}

// writeZoneState 共用队列、位置和版本的写入；完整播放区命令可同时更新设置，附加列的参数从 $10 起。
func (s *Store) writeZoneState(ctx context.Context, userID string, before, zone PersistedZone, extraAssignments string, extraValues ...any) error {
	args := append([]any{userID, zone.ZoneID, zone.Queue.CurrentEntryID, zone.PositionSeconds, zone.PositionSavedAt,
		zone.Revision, zone.QueueRevision, s.checkQueueRevision, before.QueueRevision}, extraValues...)
	arrays, args := changedQueueArrays(before.Queue, zone.Queue, args)
	result, err := s.tx.ExecContext(ctx, `UPDATE playback_zones SET
		current_entry_id=NULLIF($3,'')::uuid, position_seconds=$4, position_saved_at=$5,
		revision=$6, queue_revision=$7`+extraAssignments+arrays+`
		WHERE user_id=$1::uuid AND id=$2::uuid AND NOT archived AND (NOT $8 OR queue_revision=$9)`, args...)
	if err != nil {
		return fmt.Errorf("update playback zone: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated playback zones: %w", err)
	}
	if count == 0 {
		if s.checkQueueRevision {
			var exists bool
			if err := s.tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM playback_zones WHERE user_id=$1 AND id=$2 AND NOT archived)`, userID, zone.ZoneID).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return ErrRevisionConflict
			}
		}
		return ErrNotFound
	}
	return nil
}

// changedQueueArrays 给出需要写回的历史与随机袋赋值，参数接在 args 之后。
// 随机袋可达上万个 ID，没变时不写，保存位置就不会重写整份数组。
func changedQueueArrays(before, after queue.State, args []any) (string, []any) {
	assignments := ""
	for _, column := range []struct {
		name       string
		old, value []string
	}{{"history", before.History, after.History}, {"shuffle_bag", before.Bag, after.Bag}} {
		if slices.Equal(column.old, column.value) {
			continue
		}
		args = append(args, column.value)
		assignments += fmt.Sprintf(", %s=COALESCE($%d::text[]::uuid[],'{}')", column.name, len(args))
	}
	return assignments, args
}
