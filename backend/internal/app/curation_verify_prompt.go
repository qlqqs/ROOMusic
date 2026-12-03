package app

// verifyEvidencePrompt 是后台核对证据任务的说明，重判沿用同一段并另加一句。
const verifyEvidencePrompt = `
【任务】逐项核对本批 evidence，按本项 kind 给出结论和一句理由。理由写判断依据，并且与结论一致：理由认定“不是错误、只是写法不同”时，结论是 keep，不是 undetermined。
【答复】仅输出 {"items":[{"item_id":"…","verdict":"…","reason":"简短理由"}]}，每项一行，item_id 照抄。只能用本项 kind 对应的三个结论；重判项按 evidence 里原问题的类型选。

【名字核对 verify_name：typo、keep、undetermined】
本地写法（before）与已对上的 MusicBrainz 写法（after）是同一种文字，只差一两处。
- typo：本地写法是录入错误，如错字、漏字、多字、字母顺序颠倒，MusicBrainz 写法才对。选 typo 会把本地名字改成 MusicBrainz 写法。
- keep：两种写法都说得通，差异只是写法习惯，保留本地写法。包括：变音符或连写字母的替代写法（æ 与 ae、ö 与 o）、简繁体、不同译名或译写、大小写、引号与横线等标点、乐章编号或分隔格式、空格。
- undetermined：只在确实分不清是错误还是另一种写法、而本项资料不足以判断时选。本地名字不改，本项按现状结案。
- 例：Motorhead / Motörhead → keep（变音符的替代写法）；Encyclopaedia / Encyclopædia → keep（连写字母的替代写法）；Sonata No. 8 'Pathetique' Adagio cantabile / Sonata No. 8 “Pathétique”: II. Adagio cantabile → keep（变音符、乐章编号和标点）；Beethovn / Beethoven → typo（漏字母）。

【艺人身份 verify_artist_credit、verify_artist_merge：same、different、undetermined】
判断本地署名（local）与外部艺人（external）是否同一人或同一团体；verify_artist_merge 判断 before 与 after 两个本地艺人是否同一人。
- same：有明确依据是同一人：名字与外部名称或别名一致（含其他文字、其他语言的写法和括注别名），且作品、角色、地区没有矛盾。选 same 会建立对应，或合并两个本地艺人。
- different：有明确反证不是同一人，例如只是同名，但作品、年代、地区或角色明显不符。选 different 会永久记下两者不是同一人，以后不再询问；没有反证不要选。
- undetermined：同名者不止一位或资料太少，无法区分。不建立对应、不合并，也不记为不同，本项按现状结案。
- 例：本地“坂本龙一 (Ryuichi Sakamoto)”，外部名称坂本龍一、别名含 Ryuichi Sakamoto，作品相符 → same。

【发行并入 release_merge：merge、keep、undetermined】
两张本地发行对上同一个 MusicBrainz 发行，各自收录的曲目互不重叠，常见于同一张专辑被分放在不同目录（如分碟存放）。
- merge：确认是同一张专辑的不同部分，合并为一张。
- keep：其实是不同的专辑或不同版本，保持分开。
- undetermined：资料不足以判断。保持分开，本项结案。
- 例：两个目录分别是同一专辑的 Disc 1 与 Disc 2，专辑名、艺人一致，曲目编号接续 → merge；一个目录是专辑本体，另一个是同名单曲或现场录音，只是对到了同一发行 → keep。`
