# 用访问令牌上传音乐

下载工具、定时脚本、agent 等程序可以用访问令牌调用上传接口，把另一台机器上的音乐传进 ROOMusic。
上传和网页上传走同一套流程：只新增文件，不覆盖、不删除已有文件；每个文件夹传完后一次性放进音乐目录，并只扫描这一批。

如果程序和 ROOMusic 在同一台机器上，不需要上传：把下载目录添加为音乐目录，ROOMusic 会自动发现新文件。

## 取得令牌

用管理员账号登录，打开“设置 › Agent › MCP与访问”，新建令牌，权限选“仅上传”。

- “仅上传”令牌只能调用上传接口，不能连接管家。令牌被别人拿到时，对方也只能往音乐目录里添加文件。
- 管理员的“读写”令牌也能上传，适合已经用它接入管家的 agent。“只读”令牌和成员的令牌不能上传。
- 令牌明文只显示一次。用“仅上传”令牌上传的批次，在“最近上传”里会显示钥匙图标，悬停可以看到令牌名称。

## 现成的脚本

[`upload/roomusic-upload.sh`](upload/roomusic-upload.sh) 能上传一个文件夹或单个文件，自动分块、出错时重试，并等待这一批入库。中断后重新运行会建立新批次、从头上传，已经入库的文件不会重复放进音乐目录。需要 bash、curl、jq 和 GNU find。

```bash
mkdir -p ~/.config/roomusic
cat > ~/.config/roomusic/upload.env <<'EOF'
ROOMUSIC_URL=https://music.example.com
ROOMUSIC_TOKEN=rmt_你的令牌
EOF
chmod 600 ~/.config/roomusic/upload.env

./roomusic-upload.sh "/downloads/某专辑"            # 传到第一个可写的音乐目录
./roomusic-upload.sh "/downloads/某专辑" Music       # 传到名为 Music 的音乐目录
```

退出码：0 表示已入库（或文件都已存在），1 表示参数或配置错误（包括令牌无效、没有上传权限），2 表示上传失败（包括连不上服务器），3 表示等待入库超时（默认 30 分钟，可以用 `ROOMUSIC_WAIT_SECONDS` 调整）。

**qBittorrent 下载完成后自动上传**：在“选项 › 下载 › Torrent 完成时运行外部程序”中填写：

```
/path/to/roomusic-upload.sh "%F"
```

脚本只上传音频、歌词（lrc）、CUE、抓轨日志（log）、图片和 PDF，跳过隐藏文件和其他格式。

## 接口

所有路径以 `/api/v1/library/uploads` 开头。请求头带 `Authorization: Bearer <令牌>`；带令牌的请求不需要登录 Cookie。

| 步骤 | 请求 | 说明 |
| --- | --- | --- |
| 选目录 | `GET /targets` | `items` 中每项含 `root_id`、`name`、`writable`、`available_bytes` |
| 建批次 | `POST /`，JSON 清单 | 返回 201 和完整批次，其中每个文件都有 `id` |
| 传文件 | `PUT /{批次}/files/{文件}?offset=N`，`Content-Type: application/octet-stream` | 每块不超过 32 MiB，按顺序从 0 开始；空文件发送一次 offset=0 的空请求 |
| 查状态 | `GET /{批次}` | `status`、各文件的 `state`、`scan_id`、`scan_status`、`token_name` |
| 取消 | `DELETE /{批次}` 或 `DELETE /{批次}/folders/{组}` | 已经放进音乐目录的文件保留 |
| 最近上传 | `GET /?page=1` | 每页 10 条 |

清单示例：

```json
{
  "root_id": "<GET /targets 返回的 root_id>",
  "folders": [
    { "name": "某专辑", "files": [{ "relative_path": "某专辑/CD1/01.flac", "size": 31457280 }] },
    { "name": null, "files": [{ "relative_path": "单曲.mp3", "size": 8388608 }] }
  ]
}
```

- 文件夹组的路径以组名加斜线开头；`name` 为 null 的是零散文件组，一批最多一个，路径只有文件名。
- 路径用斜线分隔，不能是绝对路径，不能含反斜线、空段、以点开头的段或控制字符；每段最多 255 字节，全长最多 1024 字节。
- 只接受音频、lrc、cue、log 和图片、PDF 附件，清单里有其他格式时整批被拒。

**续传**：偏移和服务端已接收的字节数不一致时返回 409 `offset_conflict`，`error.details.offset` 是服务端已接收的字节数（十进制字符串），从这里继续上传。

**文件状态**：传完后，目标位置没有同名文件为 `published`；有同名且内容相同为 `same`；同名但内容不同为 `skipped`（不覆盖）。上传失败的文件为 `failed`，可以从已接收的位置重传。

**入库**：批次结束后，有新文件的批次会发起扫描，`scan_status` 依次为 `running`，然后是 `succeeded`、`incomplete`、`failed` 或 `canceled` 之一。文件都已存在时不扫描，`scan_id` 保持 null。超过 24 小时没有进展的批次会被中断并清理。

## 错误

错误响应为 `{"error":{"code","message","details"},"request_id"}`。

| HTTP | code | 含义 |
| --- | --- | --- |
| 401 | unauthorized | 令牌缺失、无效、已过期、已吊销（改密或重置密码后自动吊销），或账号已停用 |
| 403 | forbidden | 令牌不属于管理员，或者是“只读”令牌 |
| 429 | too_many_attempts | 同一来源一分钟内认证失败 30 次，暂停一分钟；与管家的 MCP 入口合并计数 |
| 400 | invalid_input / invalid_json / invalid_id | 清单、路径、偏移或标识无效 |
| 404 | not_found | 批次、文件或组不存在 |
| 409 | offset_conflict / upload_state_conflict / root_disabled | 偏移不一致、批次已结束或已取消、音乐目录已停用或移除 |
| 413 | chunk_too_large / manifest_too_large | 分块超过 32 MiB，或清单超过 1 MiB |
| 415 | unsupported_media_type | 分块的 Content-Type 不是 application/octet-stream |
| 503 | upload_unwritable / database_unavailable | 音乐目录不可写，或服务暂时不可用 |
| 507 | insufficient_space | 音乐目录空间不足 |
