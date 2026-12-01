package lan

// AudioCapabilities 描述受管设备可协商的播放与音量能力。
type AudioCapabilities struct {
	Pause          bool     `json:"pause"`
	Volume         string   `json:"volume"`
	StreamFormats  []string `json:"stream_formats"`
	FormatDeclared bool     `json:"format_declared"`
	MaxSampleRate  int      `json:"max_sample_rate"`
	MaxBitDepth    int      `json:"max_bit_depth"`
}
