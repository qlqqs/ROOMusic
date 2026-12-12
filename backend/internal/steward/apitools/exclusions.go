package apitools

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// Exclusions 用主路由表的注册模式标识入口，路径参数的实际值不参与判断。
var Exclusions = map[string]string{
	"GET /api/v1/admin/tag-writeback/releases/{id}":       "单张文件差异含歌词和路径，管家用 tag_writeback_preview 读取摘要",
	"GET /api/v1/admin/tag-writeback/releases/{id}/state": "专辑标签写入状态仅供管理员在专辑页查看",
	"POST /api/v1/admin/tag-writeback/summary":            "范围汇总仅供管理界面使用，管家只预览指定专辑",
	"POST /api/v1/admin/tag-writeback/runs":               "管家只用 tag_writeback_write 和 tag_writeback_restore 处理指定专辑",
	"GET /api/v1/admin/tag-writeback/runs/{id}":           "文件标签任务由管理员在界面查看",
	"GET /api/v1/admin/tag-writeback/runs/latest":         "文件标签历史由管理员在界面查看",
	"POST /api/v1/admin/tag-writeback/runs/{id}/cancel":   "文件标签任务由管理员在界面取消",
	"PUT /api/v1/library-roots/{id}/tag-writeback":        "标签写入授权只由管理员在设置页修改",
	"GET /api/v1/me/daily-mix":                            "本人概览加载每日推荐",
	"POST /api/v1/me/daily-mix/refresh":                   "换一批由本人在推荐卡片操作",
	"GET /api/v1/admin/audio-analysis/settings":           "音频分析设置由管理员在设置页查看",
	"PUT /api/v1/admin/audio-analysis/settings":           "音频分析设置由管理员在设置页修改",
	"GET /api/v1/admin/recommendations/settings":          "推荐设置由管理员在设置页查看",
	"PUT /api/v1/admin/recommendations/settings":          "推荐开关由管理员在设置页操作",
	"GET /api/v1/system/backups/{name}/restore":           "备份恢复与上传由管理员在设置页操作",
	"POST /api/v1/system/backups/{name}/restore":          "备份恢复与上传由管理员在设置页操作",
	"POST /api/v1/system/backups/uploads":                 "备份恢复与上传由管理员在设置页操作",
	"PUT /api/v1/system/backups/uploads/{id}":             "备份恢复与上传由管理员在设置页操作",
	"POST /api/v1/system/backups/uploads/{id}/complete":   "备份恢复与上传由管理员在设置页操作",
	"DELETE /api/v1/system/backups/uploads/{id}":          "备份恢复与上传由管理员在设置页操作",
	"/":                                                 "前端页面由浏览器访问",
	"/rest/":                                            "Subsonic 客户端协议入口",
	"/api/v1/mcp":                                       "MCP 客户端协议入口",
	"/sonos/streams":                                    "Sonos 播放设备的流入口",
	"/sonos/streams/":                                   "Sonos 播放设备的流入口",
	"/sonos/streams/{token}/audio.flac":                 "Sonos 播放设备凭令牌读取音频",
	"/upnp/streams":                                     "UPnP 播放设备的流入口",
	"/upnp/streams/":                                    "UPnP 播放设备的流入口",
	"/upnp/streams/{token}":                             "UPnP 播放设备凭令牌读取音频",
	"/upnp/streams/{token}/artwork":                     "UPnP 播放设备凭令牌读取封面",
	"GET /api/v1/setup/status":                          "首次初始化流程由安装者完成",
	"POST /api/v1/setup/admin":                          "首个管理员由安装者创建",
	"POST /api/v1/auth/login":                           "登录由用户本人完成",
	"POST /api/v1/auth/logout":                          "登录会话由用户本人结束",
	"POST /api/v1/auth/password":                        "修改本人密码由用户本人完成",
	"POST /api/v1/me/subsonic/confirm-password":         "客户端凭据的密码复核由用户本人完成",
	"POST /api/v1/me/subsonic/api-keys":                 "签发时会返回明文客户端凭据",
	"GET /api/v1/me/subsonic/api-keys/{id}/secret":      "会返回明文客户端凭据",
	"POST /api/v1/me/steward/tokens":                    "签发时会返回明文访问令牌",
	"PUT /api/v1/library/uploads/{batch}/files/{file}":  "上传分块需要二进制文件内容",
	"DELETE /api/v1/library-roots/{id}":                 "移除目录会删除其中的曲目与个人数据，只由用户在界面上操作",
	"POST /api/v1/admin/curation/redo-runs":             "全库重扫只由用户在界面上开始（ADR 0011）",
	"POST /api/v1/admin/curation/redo-runs/{id}/cancel": "全库重扫只由用户在界面上停止（ADR 0011）",
	"GET /api/v1/admin/diagnostics/ptp":                 "对时诊断供测试与管理员人工排查",
	"POST /api/v1/diagnostics/client-events":            "页面诊断记录只由浏览器上传",
	"POST /api/v1/diagnostics/probes/{probe_id}/result": "现场检查结果只由被检查的页面回传",
}

// 会话写入统一拒用，只为运行与方案控制给出具体提示。
var conversationWriteReasons = map[string]string{
	"POST /api/v1/me/steward/conversations/{id}/messages":                 "发消息启动管家运行须由用户发起",
	"POST /api/v1/me/steward/conversations/{id}/continue":                 "继续管家运行须由用户发起",
	"POST /api/v1/me/steward/conversations/{id}/cancel":                   "取消管家运行须由用户发起",
	"POST /api/v1/me/steward/conversations/{id}/plans/{plan_id}/decision": "方案取舍与填写值由用户提交",
	"POST /api/v1/me/steward/conversations/{id}/plans/{plan_id}/review":   "重新审查由用户发起",
}

// RouteAccess 给出通用接口的调用方式。两个公开字段都为空时可直接调用。
type RouteAccess struct {
	Tool      string `json:"tool,omitempty"`
	Exclusion string `json:"exclusion,omitempty"`
	code      tool.ErrorCode
}

// ClassifyRoute 以主路由的注册模式识别具名工具与例外，路径同时用于会话写入家族判定。
func ClassifyRoute(method, path, pattern string) RouteAccess {
	if pattern == "" || pattern == "/api" || pattern == "/api/" {
		return RouteAccess{Exclusion: "接口未注册", code: tool.CodeNotFound}
	}
	if reason := Exclusions[pattern]; reason != "" {
		return RouteAccess{Exclusion: reason, code: tool.CodePermissionDenied}
	}
	const conversations = "/api/v1/me/steward/conversations"
	if method != http.MethodGet && method != http.MethodHead && (path == conversations || strings.HasPrefix(path, conversations+"/")) {
		reason := conversationWriteReasons[pattern]
		if reason == "" {
			reason = "对话写入由用户发起"
		}
		return RouteAccess{Exclusion: reason, code: tool.CodePermissionDenied}
	}
	if endpoint, ok := catalogRoutes[pattern]; ok {
		if !endpoint.availableToModel() {
			return RouteAccess{Exclusion: fmt.Sprintf("目录工具 %s 不向模型开放，请使用 find_api 查找可用工具，并通过 call_api 调用", endpoint.Tool), code: tool.CodePermissionDenied}
		}
		return RouteAccess{Tool: endpoint.Tool}
	}
	return RouteAccess{}
}

func (access RouteAccess) genericError() error {
	if access.Exclusion != "" {
		return &tool.Error{Code: access.code, Message: access.Exclusion}
	}
	if access.Tool != "" {
		return &tool.Error{Code: tool.CodePermissionDenied, Message: fmt.Sprintf("请使用 find_api 查找目录工具 %s，并通过 call_api 调用", access.Tool)}
	}
	return nil
}
