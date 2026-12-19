import type { ApiResponse } from "../../../shared/api";
import { apiRequest, apiUpload, decode as d } from "../../../shared/api";

// 第三方数据源插件的管理员接口（M8，ADR 0007；合同见 .trellis/spec/backend/plugin-contracts.md）。
// 清单里的名称、作者、地址都是插件作者写的不可信文本，只按纯文本显示。
// 上游与密钥个数不设上限，与后端一致：后端只限清单整体 64 KiB。

export const PLUGIN_DISABLED_REASONS = ["hash_changed", "invalid_manifest"] as const;
export const PLUGIN_CAPABILITIES = ["cover_art", "lyrics", "artist_image", "artist_bio", "album_description", "track_search", "album_search", "album_tracks", "file_id_lookup"] as const;

const manifestDecoder = d.object({
  abi: d.literal(1),
  id: d.string({ min: 3, max: 40, pattern: /^[a-z0-9-]+$/ }),
  name: d.string({ min: 1, max: 200 }),
  author: d.string({ max: 200 }),
  version: d.string({ min: 1, max: 64 }),
  upstreams: d.array(d.object({ id: d.string({ min: 1, max: 64 }), base_url: d.string({ min: 1, max: 2048 }), min_interval_ms: d.integer({ min: 0 }) }), { max: d.unbounded }),
  keys: d.array(d.object({ name: d.string({ min: 1, max: 32 }), optional: d.optional(d.boolean()) }), { max: d.unbounded }),
  // 插件认识的文件标签（ADR 0012 D14）：扫描读出原值，识别时先按编号查专辑。没有声明时省略。
  file_ids: d.optional(d.array(d.object({ key: d.string({ min: 1, max: 64 }), formats: d.array(d.string({ min: 1, max: 8 }), { min: 1, max: 12 }), scope: d.literal("album") }), { max: 8 })),
});

export const pluginPreviewDecoder = d.object({
  manifest: manifestDecoder,
  capabilities: d.array(d.oneOf(PLUGIN_CAPABILITIES), { max: PLUGIN_CAPABILITIES.length }),
  sha256: d.string({ min: 64, max: 64, pattern: /^[0-9a-f]+$/ }),
  preview_token: d.string({ min: 1, max: 256 }),
});
export type PluginPreviewDTO = d.Infer<typeof pluginPreviewDecoder>;

export const installedPluginDecoder = d.object({
  manifest: manifestDecoder,
  capabilities: d.array(d.oneOf(PLUGIN_CAPABILITIES), { max: PLUGIN_CAPABILITIES.length }),
  sha256: d.string({ min: 64, max: 64, pattern: /^[0-9a-f]+$/ }),
  enabled: d.boolean(),
  installed_at: d.timestamp(),
  // invalid_manifest：数据库里的安装记录损坏，manifest 是按安装标识补的占位（名称即标识，版本、作者为“未知”）。
  disabled_reason: d.optional(d.oneOf(PLUGIN_DISABLED_REASONS)),
  // 最近一次成功解码的搜索里丢掉的不合格条目：条数与第一条原因（字段路径），进程重启后清零；没有丢弃时省略。
  dropped_items: d.optional(d.object({ count: d.integer({ min: 1 }), first_reason: d.string({ min: 1, max: 400 }) })),
});
export type InstalledPluginDTO = d.Infer<typeof installedPluginDecoder>;

export const decodePluginPreview = d.defineDecoder(pluginPreviewDecoder);
export const decodeInstalledPlugin = d.defineDecoder(installedPluginDecoder);
export const decodeInstalledPlugins = d.defineDecoder(d.object({ items: d.array(installedPluginDecoder, { max: 200 }) }));

const BASE = "/api/v1/admin/plugins" as const;

/** 上传插件包（zip：manifest.json + plugin.wasm）做预检：返回清单、能力、要访问的地址与密钥、哈希与确认令牌；包不合格时 400 invalid_plugin。 */
export function previewPlugin(file: File, onProgress?: (fraction: number) => void): Promise<ApiResponse<PluginPreviewDTO>> {
  const form = new FormData();
  form.append("file", file);
  return apiUpload({ path: `${BASE}/preview`, form, ...(onProgress === undefined ? {} : { onProgress }) }, decodePluginPreview);
}

/** 确认安装预检过的包（默认不启用；在设置 › 插件里打开它的开关）。 */
export function installPlugin(previewToken: string): Promise<ApiResponse<InstalledPluginDTO>> {
  return apiRequest({ method: "POST", path: BASE, body: { preview_token: previewToken } }, decodeInstalledPlugin);
}

export function fetchPlugins(signal?: AbortSignal): Promise<ApiResponse<{ items: InstalledPluginDTO[] }>> {
  return apiRequest({ method: "GET", path: BASE, signal }, decodeInstalledPlugins);
}

/** 删除插件：停用并删除文件；它写入的内容不自动撤销（用“撤销来自它的全部自动修改”）。 */
export function deletePlugin(id: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "DELETE", path: `${BASE}/${encodeURIComponent(id)}` as const }, () => null);
}
