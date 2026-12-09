// Package ptp 实现 AirPlay 使用的局域网双步时钟。
package ptp

type Status struct {
	Available     bool   `json:"available"`
	Role          string `json:"role,omitempty"`
	ClockID       uint64 `json:"clock_id"`
	GrandmasterID uint64 `json:"grandmaster_id"`
	OffsetNS      int64  `json:"offset_ns"`
	Reason        string `json:"reason,omitempty"`
}

// 接收端有时在 RECORD 后才发送 Sync。此时可以开始协商，交付音频仍需 Available。
func (s Status) CanNegotiate() bool {
	return s.ClockID != 0 && (s.Available || s.Role == "follower" && s.Reason == "clock_unlocked")
}
