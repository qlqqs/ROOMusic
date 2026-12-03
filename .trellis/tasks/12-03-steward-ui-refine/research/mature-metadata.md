# 成熟方案：音乐资料库的元数据改动审阅（2026-12-03 查阅）

- MusicBrainz Picard 3.0：元数据表三列 Tag | Original Value | New Value；新增绿、修改暗金（#b8860b）、删除红；3.0 起值内按词标差异（删去淡红底、新增淡绿底）。https://picard-docs.musicbrainz.org/en/v3.0/getting_started/screen_main.html
- MusicBrainz 网站的编辑：字段 | 旧值 | 新值，值内删去淡红底、新增淡绿底。https://github.com/metabrainz/musicbrainz-server
- beets：Match 百分比按阈值着色，`≠` 标出改动字段，原值删去部分红、新值新增部分绿。https://beets.readthedocs.io/en/stable/guides/tagger.html
- Mp3tag：确认窗口里字段旁有复选框，逐项取舍。https://docs.mp3tag.de/tag-sources/import/
- Linear Triage Intelligence：建议单独成块，可 accept / decline、悬停看理由；系统建议与人设的值视觉上区分。https://linear.app/docs/triage-intelligence
- GitHub “Assign to Copilot”：交出时可附提示；时间线写 “Copilot has started work”。https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/use-cloud-agent-on-github

借鉴到本任务：原值、新值分列对齐，值内标出改动的字（R2）。用户最终选的是红底旧值、绿底新值（prd D9），与 Picard 3.0、MusicBrainz 的做法一致。
