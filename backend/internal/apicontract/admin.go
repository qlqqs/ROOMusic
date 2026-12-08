package apicontract

const (
	DefaultOperationGroupLimit = 8
	MaxOperationGroupLimit     = 50
)

const (
	OperationSourceCuration    = "curation"
	LibraryRootDisabled        = "disabled"
	LibraryRootOperationRemove = "remove"
	ErrorScanRunning           = "scan_running"
	ScanModeIncremental        = "incremental"
	ScanModeFull               = "full"
)

func ScanModes() []string    { return []string{ScanModeIncremental, ScanModeFull} }
func ProxySchemes() []string { return []string{"http", "socks5"} }

const (
	LANDeviceUPnP    = "upnp"
	LANDeviceCast    = "cast"
	LANDeviceAirPlay = "airplay"
	LANCodecFLAC     = "flac"
	LANCodecALAC     = "alac"
)

func ManualLANDeviceKinds() []string { return []string{LANDeviceUPnP, LANDeviceCast, LANDeviceAirPlay} }
func CastCodecs() []string           { return []string{"mp3", "aac", LANCodecFLAC} }
func LANDeviceCodecs() []string      { return append(CastCodecs(), LANCodecALAC) }
func SlimProtoVolumeModes() []string { return []string{"number", "fixed"} }
