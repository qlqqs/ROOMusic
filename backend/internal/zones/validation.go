package zones

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func validName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) >= 1 && utf8.RuneCountInString(name) <= 64 && !strings.ContainsRune(name, 0)
}
func validMode(mode queue.Mode) bool {
	return mode == queue.ModeSequential || mode == queue.ModeRepeatAll || mode == queue.ModeRepeatOne || mode == queue.ModeShuffle
}
func validateSettings(p SettingsPatch) error { return ValidateSettingsPatch(p) }
func validateCommand(c Command) error {
	switch c.Command {
	case "play_tracks", "replace_queue", "play_next", "enqueue":
		if len(c.TrackIDs) == 0 || ((c.Command == "play_tracks" || c.Command == "replace_queue") && len(c.TrackIDs) > queue.MaxQueueEntries) {
			return ErrInvalidInput
		}
		for _, id := range c.TrackIDs {
			if !validID(id) {
				return ErrInvalidInput
			}
		}
	case "play_entry", "remove_entry":
		if !validID(c.EntryID) {
			return ErrInvalidInput
		}
		if c.StartPositionSeconds != nil && !validSeconds(*c.StartPositionSeconds) {
			return ErrInvalidInput
		}
	case "move_entry":
		if !validID(c.EntryID) || c.ToIndex < 0 {
			return ErrInvalidInput
		}
	case "set_mode":
		if !validMode(c.Mode) {
			return ErrInvalidInput
		}
	case "seek":
		if !finite(c.PositionSeconds) || c.PositionSeconds < 0 {
			return ErrInvalidInput
		}
	case "set_settings":
		return validateSettings(c.Settings)
	case "transfer":
		if !validID(c.TargetZoneID) {
			return ErrInvalidInput
		}
	case "clear_queue", "shuffle_queue", "play", "pause", "stop", "next", "previous", "retry":
	default:
		return ErrInvalidInput
	}
	return nil
}
func normalizeCommand(c Command) Command {
	c.EntryID = strings.ToLower(c.EntryID)
	c.TargetZoneID = strings.ToLower(c.TargetZoneID)
	c.TrackIDs = append([]string(nil), c.TrackIDs...)
	for i, id := range c.TrackIDs {
		c.TrackIDs[i] = strings.ToLower(id)
	}
	return c
}
