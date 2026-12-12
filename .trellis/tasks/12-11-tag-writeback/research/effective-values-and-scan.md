# 有效值、待核实与写回后的扫描影响（2026-12-11 只读调研）

## 有效值计算
- 视图 `catalog_layer_values`（`migrations/0177_catalog_query_indexes.sql:103-221`）→ `fieldresolve.Resolve`（`catalog/fieldresolve/resolve.go:147-241`）→ 物化 `catalog_field_layers`（`0123_catalog_field_layers.sql:34-45`，rank/valid/shown），`catalog/internal/fieldlayers/refresh.go:69-134`。有效值 = shown 行；`release_effective`（`0123:155-168`）、`track_effective`（`0177:223-233`）。
- 层序（`fieldresolve/fields.go:46`）：人工 > 模型 > 扫描 > 外部 > 程序。模型层看 withdrawn、scope_valid、scan_basis（`fields.go:63-71`，`resolve.go:327-367`）。
- 字段表 `fieldresolve/fields.go:101-148`：
  - 发行：title、album_artist、year/release_date/first_release_date、genre（多值）、label、catalog_number、barcode、album_types、media_type、country、edition（无标准标签）、source_type（无）、artwork、album_title（派生，无）、alias（只作线索，无）。
  - 曲目：title、artist、track_number、disc_number、isrc、lyrics、works（work_title）、role_credits、duration_ms（不写）、recording_title（仅外部）、alias（无）。
  - 只有扫描值、无分层：乐章、碟标题、轨/碟总数、ReplayGain、注释、MBID。
- 署名：主署名有效值是展示串（如 `A / B feat. C`）；逐人拆分在 `artist_credits`（`0026_artist_catalog.sql:22-29`），选择规则 `artistgraph/credits_sql.go:7-30`；角色署名 role_credits 拆分经 `Rows.RoleCreditParts()`（`resolve.go:115`）。

## 待核实
- 待核实模型值会写入并显示（`issue-review-contracts.md:31`），须另外过滤：`trustedCurationField`（`catalog/curation_evidence.go:261-263`）经 `curation_review_values`（`0137_remove_correction_format_retry.sql:15-22`）看 unverified；流派逐项（`curation_evidence.go:271-278`）。
- 插件待核实媒体：`release_external_artworks.unverified_plugin_version`、`track_external_lyrics.unverified_plugin_version`（`0152_plugin_unverified_media.sql:10-11`）。
- 推断扫描值：`track_observations.inferred` 与 filename_fallback 等非标签来源（`curation/fill_input.go:335`）；编号图片兜底封面 `fallback:true`。

## 写回 FLAC ARTIST 后会发生什么（不做特殊处理时）
1. 目录签名含 size+纳秒 mtime（`library/scan_dir_states.go:77`）→ 增量重扫（2 分钟静默）。
2. 解析缓存失效（`library/parse_cache.go:126`）。
3. 身份不变：内容指纹只看音频（`parser/fingerprint.go:20`），曲目/发行 UUID 与修正保留。
4. 扫描事实整体替换，旧标签不保留（`library-scan-pipeline.md:92`）。
5. 新扫描值 = 修正值，来源变“扫描”；模型行 scan_basis 过期 → stale；无快照外部值也 stale。
6. 修正范围 source_digest 变（`fill_input.go:259-278,316-377`）→ 整个目录范围模型值 scope_invalid（`correction_scopes.go:184-186`）→ 本地复核（`correction_reverify.go:117-126`），引文找不到则 `resetChangedCorrection` 回 waiting，模型重跑；此时修正值已是“真实标签”，形成回路。
7. 识别：`curation_release_file_digest` 含 size+mtime（`0102_curation_program_match.sql:1-14`）→ 重新识别，按文件摘要的“不对应”确认失效（`curation-contracts.md:293`）。
8. 响度、波形、声音向量有效性快照含 size+mtime（`audio-analysis-contracts.md:24-35,46`）→ 全部重算；CUE 父文件所有分轨一起失效。

## 现成可借鉴
- 没有“文件原始标签”概念。可借鉴：`source_kind='model_inferred'`（`catalog/ingest/organizer_groups.go:49-56`，被 `fill_input.go:335` 排除）；`legacy_bytes_*` 观察（`catalog/curation_local_evidence.go:186-194`）；`parser.ParseOpenedAudioFileWithRawTags`（`parser/parser.go:111-116`）有大小上限（`raw_tags.go:10-20`），不够做无损备份。

## CUE
- 虚拟轨先复制父文件内嵌观察，再用 CUE 文本覆盖（`library/scanner.go:735-881`）；CUE 有值时改父文件内嵌标签不生效，须改 .cue（编码保持，`parser/cue.go:172`）。
- 虚拟路径 `sheet.cue#track-N@parent#index-M`（`scanner.go:814`）；修正层按父文件算文件（`0124_catalog_attention_items.sql:38`）。
