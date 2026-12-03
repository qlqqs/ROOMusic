# 管家后台核对类提示词重写：定义每个选项

## 目标

后台“核对证据”这类任务（名字核对、艺人身份、发行并入，以及复用同一段提示词的重判）按选项写清含义、判断标准和后果，并给出例子。目的是让结论和理由一致，减少不必要的“拿不准”。同时只读统计“候选选择”的结论质量，再决定要不要改它。

## 背景（生产只读数据，2026-12-03）

- 现行提示词在 `backend/internal/app/curation_model.go` 的 `backgroundPrompt(model.VerifyEvidence)`，只有一句：“名字选 typo、keep、undetermined。艺人身份选 same、different、undetermined。发行并入选 merge、keep、undetermined。”
  - 没有定义各选项；
  - 没有说明 kind 和选项的对应：`verify_artist_merge` 用 same/different，`release_merge` 用 merge/keep；
  - 没有说明选项的后果：typo 改成 MusicBrainz 写法；different 永久写入否定对；merge 合并发行。
- `verify_name` 共 45 条：undetermined 38、kept 7、typo 0。undetermined 中有 35 条是同一张专辑 “Leaether Strip / Leæther Strip”，模型理由写着“不属错字，与全碟写法一致”，结论却选了 undetermined，理由和结论不一致。
- 其余几类：`verify_artist_credit` 84 条，多数由程序结案（different 61、stale 18），模型参与的是 kept 3、model_verified 2；`verify_artist_merge` model_verified 2；`rejudge` 4 条。
- 按规范（`curation-contracts.md` 第 468 行），keep 和 undetermined 都不改本地名字；different 会永久写入 `curation_artist_negative_pairs`。

## 需求

- R1：把 VerifyEvidence 提示词改成分块写法：
  - 任务；
  - 答复格式（JSON 结构不变）；
  - 名字核对：typo、keep、undetermined；
  - 艺人身份（verify_artist_credit、verify_artist_merge）：same、different、undetermined；
  - 发行并入（release_merge）：merge、keep、undetermined。
  
  每个选项写明含义、判断标准和后果，再给出通用例子（不用用户曲库里的真实名字）。
- R2：要求理由和结论一致。理由认定“只是写法不同”时，结论应是 keep，而不是 undetermined。
- R3：different 会永久生效，要写明“没有反证不要选”。
- R4：重判（rejudge）沿用这段提示词，后面追加的那句保持不变。
- R5：同步规范中描述后台核对提示词的段落（如有）。
- R6（只读，另行汇报）：统计 `release_match` 候选选择的结论分布（选中、拿不准、给出线索），以及能核实的选错情况，作为是否改候选选择提示词的依据。

## 验收

- AC1：单测断言提示词包含三类各自的选项、“理由与结论一致”的要求，以及 different 的永久后果说明。
- AC2：合入前跑依赖门禁、`internal/app` 整包单测；按名跑涉及核对类后台任务的集成用例。
- AC3（部署后，需用户授权）：对生产上 `verify_name` 结论为 undetermined 的项（若能触发重判）或新产生的核对项，观察结论分布与理由是否一致。

## 不做

- 不改答复的 JSON 结构、解码、选项集合、写入规则。
- 不改候选选择提示词（R6 只统计数据，不改代码）。

## 决定记录

- 用户 2026-12-03 选择“先改名字核对，再查候选选择”。提示词由主代理亲自撰写。
