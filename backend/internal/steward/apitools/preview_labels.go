package apitools

import "github.com/qlqq/roomusic/backend/internal/platform/i18n"

// 参数名和值分开翻译，避免把用户起的名字或模型名称误当成枚举。
var paramLabels = map[string]i18n.Text{
	"action":                i18n.T("操作", "Action"),
	"address":               i18n.T("设备地址", "Device address"),
	"airplay_enabled":       i18n.T("AirPlay", "AirPlay"),
	"capability":            i18n.T("能力", "Capability"),
	"cast_enabled":          i18n.T("Google Cast", "Google Cast"),
	"codec":                 i18n.T("音频格式", "Audio format"),
	"daily_token_limit":     i18n.T("每日用量上限", "Daily token limit"),
	"default_mode":          i18n.T("默认模式", "Default mode"),
	"disabled":              i18n.T("停用", "Disabled"),
	"display_name":          i18n.T("显示名称", "Display name"),
	"enabled":               i18n.T("开关", "Enabled"),
	"endpoint":              i18n.T("模型地址", "Model endpoint"),
	"field":                 i18n.T("素材", "Content"),
	"host":                  i18n.T("主机", "Host"),
	"hour":                  i18n.T("扫描时间（时）", "Scan time (hour)"),
	"ignored":               i18n.T("忽略提醒", "Ignore alerts"),
	"kind":                  i18n.T("设备类型", "Device type"),
	"lang":                  i18n.T("语言", "Language"),
	"max_bit_depth":         i18n.T("最高位深（位）", "Maximum bit depth (bits)"),
	"max_request_tokens":    i18n.T("单次用量上限", "Token limit per request"),
	"max_sample_rate":       i18n.T("最高采样率（Hz）", "Maximum sample rate (Hz)"),
	"members_enabled":       i18n.T("允许成员使用管家", "Allow members to use Steward"),
	"mode":                  i18n.T("方式", "Mode"),
	"model":                 i18n.T("模型", "Model"),
	"model_concurrency":     i18n.T("同时运行的模型任务数", "Concurrent model tasks"),
	"name":                  i18n.T("名称", "Name"),
	"native_search":         i18n.T("模型联网搜索", "Model web search"),
	"path":                  i18n.T("子目录", "Subfolder"),
	"paused":                i18n.T("暂停整理", "Pause curation"),
	"poll_interval_minutes": i18n.T("扫描间隔（分钟）", "Scan interval (minutes)"),
	"port":                  i18n.T("端口", "Port"),
	"protocol":              i18n.T("模型协议", "Model protocol"),
	"reasoning_effort":      i18n.T("思考强度", "Reasoning effort"),
	"review_model":          i18n.T("审查模型", "Review model"),
	"scheme":                i18n.T("代理类型", "Proxy type"),
	"scope":                 i18n.T("范围", "Scope"),
	"search_source":         i18n.T("搜索来源", "Search source"),
	"searxng_url":           i18n.T("SearXNG 地址", "SearXNG address"),
	"shared":                i18n.T("共享设备", "Shared device"),
	"slimproto_enabled":     i18n.T("SlimProto", "SlimProto"),
	"status":                i18n.T("状态", "Status"),
	"text":                  i18n.T("简介", "Bio"),
	"tool_support":          i18n.T("工具调用", "Tool calling"),
	"upnp_enabled":          i18n.T("UPnP", "UPnP"),
	"verdict":               i18n.T("核对结论", "Review decision"),
	"username":              i18n.T("用户名", "Username"),
	"volume":                i18n.T("音量控制", "Volume control"),
}

var enumLabels = map[string]map[string]i18n.Text{
	"capability":   {"identification": i18n.T("识别", "Identification"), "cover_art": i18n.T("封面", "Cover art"), "lyrics": i18n.T("歌词", "Lyrics"), "artist_image": i18n.T("艺人图片", "Artist image"), "artist_bio": i18n.T("艺人简介", "Artist bio")},
	"verdict":      {"same": i18n.T("同一身份", "Same identity"), "different": i18n.T("不同身份", "Different identity"), "keep": i18n.T("保留本地", "Keep local")},
	"action":       {"review": i18n.T("标为已核对", "Mark as reviewed"), "unreview": i18n.T("取消核对", "Unmark as reviewed"), "join": i18n.T("加入专辑", "Join album"), "detach": i18n.T("分为独立专辑", "Split into a separate album")},
	"codec":        {"mp3": i18n.T("MP3", "MP3"), "aac": i18n.T("AAC", "AAC"), "flac": i18n.T("FLAC", "FLAC"), "alac": i18n.T("ALAC", "ALAC")},
	"default_mode": {"assistant": i18n.T("助手", "Assistant"), "steward": i18n.T("管家", "Steward"), "operator": i18n.T("操作员", "Operator")},
	"field":        {"bio": i18n.T("简介", "Bio"), "image": i18n.T("图片", "Image")},
	"kind":         {"upnp": i18n.T("UPnP", "UPnP"), "cast": i18n.T("Google Cast", "Google Cast"), "airplay": i18n.T("AirPlay", "AirPlay"), "": i18n.T("自动识别", "Auto-detect")},
	"lang":         {"zh": i18n.T("中文", "Chinese"), "en": i18n.T("英文", "English")},
	"mode": {"aliases": i18n.T("按署名", "By credit"), "albums": i18n.T("按专辑", "By album"), "set": i18n.T("指定名称", "Set name"), "auto": i18n.T("自动选择名称", "Choose name automatically"),
		"incremental": i18n.T("增量扫描", "Incremental scan"), "full": i18n.T("完整扫描", "Full scan"), "unsettled": i18n.T("仅未定结果", "Unresolved results only")},
	"native_search":    {"supported": i18n.T("支持", "Supported"), "unsupported": i18n.T("不支持", "Not supported"), "unknown": i18n.T("未知", "Unknown")},
	"protocol":         {"openai": i18n.T("OpenAI Chat Completions", "OpenAI Chat Completions"), "responses": i18n.T("OpenAI Responses", "OpenAI Responses"), "messages": i18n.T("Anthropic Messages", "Anthropic Messages"), "": i18n.T("自动选择", "Select automatically")},
	"reasoning_effort": {"low": i18n.T("低", "Low"), "medium": i18n.T("中", "Medium"), "high": i18n.T("高", "High")},
	"scheme":           {"http": i18n.T("HTTP", "HTTP"), "socks5": i18n.T("SOCKS5", "SOCKS5")},
	"scope":            {"all": i18n.T("全部", "All"), "release": i18n.T("指定专辑", "Selected album"), "version_uncertain": i18n.T("版本不确定的专辑", "Albums with uncertain editions")},
	"search_source":    {"none": i18n.T("关闭", "Off"), "searxng": i18n.T("SearXNG", "SearXNG"), "tavily": i18n.T("Tavily", "Tavily"), "native": i18n.T("模型自带搜索", "Model's built-in search")},
	"status":           {"disabled": i18n.T("停用", "Disabled")},
	"tool_support":     {"supported": i18n.T("支持", "Supported"), "unsupported": i18n.T("不支持", "Not supported"), "unconfirmed": i18n.T("待确认", "Unconfirmed")},
	"volume":           {"number": i18n.T("可调音量", "Adjustable volume"), "fixed": i18n.T("固定音量", "Fixed volume")},
}

var webSearchLabel = i18n.T("网络搜索", "Web search")

var sourceProducts = map[string]string{
	"musicbrainz": "MusicBrainz", "discogs": "Discogs", "wikidata": "Wikidata",
	"coverartarchive": "Cover Art Archive", "commons": "Wikimedia Commons", "wikipedia": "Wikipedia",
	"fanarttv": "Fanart.tv", "theaudiodb": "TheAudioDB", "acoustid": "AcoustID", "lrclib": "LRCLIB",
	"web_search": webSearchLabel.Zh,
}

// SourceProductName 返回内置来源的展示名，插件名由 app 读取。
func SourceProductName(id string) string { return sourceProducts[id] }

func keyName(slot string, locale i18n.Locale) string {
	switch slot {
	case "project", "application":
		return i18n.T("应用密钥", "Application key").In(locale)
	case "personal", "user":
		return i18n.T("个人密钥", "Personal key").In(locale)
	case "api_key":
		return i18n.T("服务密钥", "Service key").In(locale)
	default:
		return slot
	}
}
