package apitools

// 参数名和值分开翻译，避免把用户起的名字或模型名称误当成枚举。
var paramLabels = map[string]string{
	"action": "操作", "address": "设备地址", "airplay_enabled": "AirPlay", "capability": "能力", "cast_enabled": "Google Cast",
	"codec": "音频格式", "daily_token_limit": "每日用量上限", "default_mode": "默认模式",
	"disabled": "停用", "display_name": "显示名称", "enabled": "开关", "endpoint": "模型地址",
	"field": "素材", "host": "主机", "hour": "扫描时间（时）", "ignored": "忽略提醒",
	"kind": "设备类型", "lang": "语言", "max_bit_depth": "最高位深（位）", "max_request_tokens": "单次用量上限",
	"max_sample_rate": "最高采样率（Hz）", "members_enabled": "允许成员使用管家",
	"mode": "方式", "model": "模型", "model_concurrency": "同时运行的模型任务数",
	"name": "名称", "native_search": "模型联网搜索", "path": "子目录", "paused": "暂停整理",
	"poll_interval_minutes": "扫描间隔（分钟）", "port": "端口", "protocol": "模型协议",
	"reasoning_effort": "思考强度", "review_model": "审查模型", "scheme": "代理类型",
	"scope": "范围", "search_source": "搜索来源", "searxng_url": "SearXNG 地址",
	"shared": "共享设备", "slimproto_enabled": "SlimProto", "status": "状态",
	"text": "简介", "tool_support": "工具调用", "upnp_enabled": "UPnP",
	"verdict": "核对结论", "username": "用户名", "volume": "音量控制",
}

var enumLabels = map[string]map[string]string{
	"capability":   {"identification": "识别", "cover_art": "封面", "lyrics": "歌词", "artist_image": "艺人图片", "artist_bio": "艺人简介"},
	"verdict":      {"same": "同一身份", "different": "不同身份", "keep": "保留本地"},
	"action":       {"review": "标为已核对", "unreview": "取消核对", "join": "加入专辑", "detach": "分为独立专辑"},
	"codec":        {"mp3": "MP3", "aac": "AAC", "flac": "FLAC", "alac": "ALAC"},
	"default_mode": {"assistant": "助手", "steward": "管家", "operator": "操作员"},
	"field":        {"bio": "简介", "image": "图片"},
	"kind":         {"upnp": "UPnP", "cast": "Google Cast", "airplay": "AirPlay", "": "自动识别"},
	"lang":         {"zh": "中文", "en": "英文"},
	"mode": {"aliases": "按署名", "albums": "按专辑", "set": "指定名称", "auto": "自动选择名称",
		"incremental": "增量扫描", "full": "完整扫描", "unsettled": "仅未定结果"},
	"native_search":    {"supported": "支持", "unsupported": "不支持", "unknown": "未知"},
	"protocol":         {"openai": "OpenAI Chat Completions", "responses": "OpenAI Responses", "messages": "Anthropic Messages", "": "自动选择"},
	"reasoning_effort": {"low": "低", "medium": "中", "high": "高"},
	"scheme":           {"http": "HTTP", "socks5": "SOCKS5"},
	"scope":            {"all": "全部", "release": "指定专辑", "version_uncertain": "版本不确定的专辑"},
	"search_source":    {"none": "关闭", "searxng": "SearXNG", "tavily": "Tavily", "native": "模型自带搜索"},
	"status":           {"disabled": "停用"},
	"tool_support":     {"supported": "支持", "unsupported": "不支持", "unconfirmed": "待确认"},
	"volume":           {"number": "可调音量", "fixed": "固定音量"},
}

var sourceProducts = map[string]string{
	"musicbrainz": "MusicBrainz", "discogs": "Discogs", "wikidata": "Wikidata",
	"coverartarchive": "Cover Art Archive", "commons": "Wikimedia Commons", "wikipedia": "Wikipedia",
	"fanarttv": "Fanart.tv", "theaudiodb": "TheAudioDB", "acoustid": "AcoustID", "lrclib": "LRCLIB",
	"web_search": "网络搜索",
}

// SourceProductName 返回内置来源的展示名，插件名由 app 读取。
func SourceProductName(id string) string { return sourceProducts[id] }

func (n previewNames) source(id string) string {
	if product := SourceProductName(id); product != "" {
		return product
	}
	return n.get("source", id)
}

func keyName(slot string) string {
	switch slot {
	case "project", "application":
		return "应用密钥"
	case "personal", "user":
		return "个人密钥"
	case "api_key":
		return "服务密钥"
	default:
		return slot
	}
}
