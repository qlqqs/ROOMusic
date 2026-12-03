---
name: album-curation
description: 调查并整理一张专辑的本地归组与外部来源对应。
min_role: admin
---

# 整理一张专辑

优先使用专用工具。需要其他管理功能时，用 `find_api` 按页面或用途查找，再用 `call_api` 传入工具名和参数。用户填写的字段留给方案卡。

核对问题、采用 MusicBrainz 名称和单字段编辑可省略 `outcome`，后端会按证据填写中文字段名和完整值。单字段编辑要表达改用外部值时填 `{"kind":"adopt","source":"MusicBrainz"}`，新值仍写在编辑工具的业务参数里。需要用户先操作时，用 `kind=step`，用祈使句填 `step`，后续操作可填 `then`。

处理整个管理列表时，用 `load_skill` 加载 `admin-queues`。

1. 调用 `get_release` 和 `get_release_evidence` 找到发行和来源相对路径，用 `list_library_roots` 取得根 ID，然后用 `list_library_directory` 列出相关目录。用 `read_library_file` 读 CUE、抓轨日志、NFO 和音频标签。核实实际有哪些碟和曲目，检查是否混进其他专辑或遗漏另一个碟目录。查看标签的 `inferred_fields`，区分文件原有标签和从文件名推断的值。
2. 先从抓轨日志找光盘目录（TOC）或 Disc ID，从 NFO 和标签找条码、目录号及已有的外部编号。有 MusicBrainz 发行编号时用 `get_music_metadata` 取所需字段。有发行组编号时用这个工具的 `release_group` 读取版本清单，按 `next_offset` 续页，用清单里的载体、曲数和条码筛选。工具返回已保存的资料时，直接核对，并用 `fetched_at` 告诉用户资料是哪天查的。只有条码或目录号时，用 `search_music_metadata` 按 `barcode` 或 `catno` 查发行。拿到候选后可用 `media`、`discids` 核对日志里的光盘信息。缺少可查询的编号时按专辑名和艺人搜。网络专辑也可以从艺人的 MusicBrainz 编号查名下发行。
3. 用 `get_music_metadata` 读取候选发行的媒体和录音。逐碟核对曲数与顺序，逐首核对时长；CUE 以分轨时间为准。标题相似只能帮助找候选。
4. 文件混放或扫描归错时，先用 `regroup_local_files` 修正归组。受保护的发行先用 `list_operations` 找到原外部对应或人工合并，再用 `revert_operation` 撤销对应的操作。等确认扫描生效后重读发行和目录，再认版本。
5. 找到符合用户版本要求的发行时，调用 `match_release_external` 建立对应。整理链会补能从外部对应得到的字段，识别出的字段由这条流程写入。
6. 工具拒绝写入时读冲突码和具体原因。换一个候选或补查一次相应证据；连续两次遇到同一原因就停下，向用户说明核对结果和卡住的原因。
7. MusicBrainz 没有合适的候选时，用 `api_plugin_candidates` 按本地发行 `id`、启用的 `source=plugin:<id>` 查专辑，必要时传 `title`、`artist`。按名字和本地、候选的碟数与曲数选定后，用 `match_release_external` 传 `release_id`、`entity=release`、同一 `source` 和 `external_id`，只对位补写相同碟号、曲序的曲目。查完仍找不到符合用户要求的版本，就说明查了什么、为什么没对上。这张专辑在「有冲突」或「未匹配」列表里时，用 `load_skill` 读取 `admin-queues` 的外部匹配说明，按那里给的步骤提议忽略。已配置联网搜索时，可用 `web_search` 和 `fetch_page` 查艺人、厂牌或发行方的官方页面，先把找到的字段与链接给用户看，获得同意后才用 `correct_release` 或 `correct_track`。年份和厂牌需要来源支持。需要补全艺人资料时，提示用户将艺人交给艺人联网。
8. 无专辑标签的单轨是散曲，只认 MusicBrainz 录音。有专辑标签的单曲仍按专辑流程核对，缺曲时最多认到发行组。
9. 封面或歌词出现 `plugin_unverified` 时按 `admin-queues` 的元数据问题流程核对保留或撤销；拿不准时保留并写理由收尾。
10. 复用同一查询的结果。音乐资料查询失败时，告诉用户哪一步没查完，继续核对已有证据。等用户要求再查时，用原来的条件重查那一步。接近单次运行上限时，说明已查证的文件、候选、已完成的操作和待核实的项目，等用户说“继续”。
