package program

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func selectedMismatch(e catalog.CurationEvidence, c Candidate, codes []string, snapshot MatchSnapshot, issue partialMismatch) *operations.Failure {
	if issue.code != "" {
		codes = nil
		if len(e.Tracks) != c.TrackCount {
			codes = append(codes, "track_count")
		}
		reason := issue.code
		if reason == "overlapping_positions" || reason == "position_gap" {
			reason = "position_conflict"
		}
		if !slices.Contains(codes, reason) {
			codes = append(codes, reason)
		}
	}
	if len(codes) == 0 {
		codes = []string{"insufficient_corroboration"}
	}
	var notes []string
	if issue.code != "" {
		if c.Release != nil && len(e.Tracks) != c.TrackCount {
			notes = append(notes, fmt.Sprintf("本地 %d 首，外部 %d 首", len(e.Tracks), c.TrackCount))
		}
		note := issue.describe(snapshot)
		if note == "" {
			note = selectedFieldReason(e, c, issue.code)
		}
		notes = append(notes, note)
		if issue.code == "track_title_mismatch" && len(e.Tracks) > c.TrackCount {
			notes = append(notes, "外部曲目尚未全部按顺序对上，加曲只允许在末尾")
		}
	} else {
		for _, code := range codes {
			note := selectedTrackReason(e, c, code, snapshot)
			if note == "" {
				note = selectedFieldReason(e, c, code)
			}
			if !slices.Contains(notes, note) {
				notes = append(notes, note)
			}
		}
	}
	if (c.Method == "acoustid" || c.Method == "isrc" || snapshot.Method == "acoustid" || snapshot.Method == "isrc") &&
		slices.ContainsFunc(codes, func(code string) bool {
			return code == "title_mismatch" || code == "artist_mismatch" || code == "title_artist_mismatch"
		}) {
		notes = append(notes, "按录音接受名字差异需要逐首声纹或逐首 ISRC 吻合、标题有关联，且艺人有共同成员；仅与外部分号前的作曲家同名不足以确认")
	}
	code := "insufficient_corroboration"
	if slices.Contains(codes, "suppressed") {
		code = "suppressed"
		notes = append(notes, "请到自动整理设置的“不再提出”中清除该对应后重试")
	}
	reasons := strings.Join(codes, "、")
	err := operations.Conflict(code, strings.Join(notes, "；")+"（"+reasons+"）")
	err.Details = map[string]string{"conflicts": strings.Join(codes, ",")}
	return err
}

func selectedValue(s string) string { return cmp.Or(summaryText(s), "未提供") }
func observedName(value string, placeholder bool) string {
	if placeholder && value != "" {
		return value + "（占位值）"
	}
	return value
}

func fieldValues(field, local, remote string) string {
	return fmt.Sprintf("%s：本地《%s》，外部《%s》", field, selectedValue(local), selectedValue(remote))
}

func selectedFieldReason(e catalog.CurationEvidence, c Candidate, code string) string {
	r := c.Release
	if code == "external_id_mismatch" {
		var returned string
		if r != nil {
			returned = r.ID
		} else if c.Recording != nil {
			returned = c.Recording.ID
		}
		if returned == "" {
			return "MusicBrainz 未找到所选编号 " + c.ExternalID + " 的详情"
		}
		return "所选 MusicBrainz 编号为 " + c.ExternalID + "，外部返回的编号为 " + returned
	}
	if r == nil {
		if c.Recording != nil {
			return "本地曲目与所选录音的资料不足以确认对应"
		}
		return "缺少可以核实所选编号 " + c.ExternalID + " 的资料"
	}
	title := fieldValues("专辑名", observedName(e.Title, e.TitlePlaceholder), r.Title)
	artist := fieldValues("专辑艺人", observedName(albumArtist(e), e.ArtistPlaceholder), credits(r.Artists))
	switch code {
	case "track_count":
		return fmt.Sprintf("本地 %d 首，外部 %d 首，未能逐首配对", len(e.Tracks), releaseCandidate("", *r).TrackCount)
	case "media_count_mismatch", "flattened_discs":
		local := localDiscCounts(e)
		var remote []int
		for _, m := range r.Media {
			remote = append(remote, max(m.TrackCount, len(m.Tracks)))
		}
		return fmt.Sprintf("逐碟曲数不同：本地 %d 碟 %v 首，外部 %d 碟 %v 首", len(local), local, len(remote), remote)
	case "title_mismatch":
		return title
	case "artist_mismatch":
		return artist
	case "title_artist_mismatch", "tag_text_mismatch":
		return title + "；" + artist
	case "barcode_mismatch":
		return fieldValues("版本条码", strings.Join(e.Barcodes, "、"), r.Barcode)
	case "catalog_mismatch":
		return fieldValues("唱片目录号", e.CatalogNumber, strings.Join(releaseCandidate("", *r).CatalogNumbers, "、"))
	case "media_format_mismatch":
		var formats []string
		for _, m := range r.Media {
			formats = append(formats, m.Format)
		}
		medium := e.MediaType
		if e.Automatic["media_type"] || e.Corrected["media_type"] {
			medium = e.ScanMediaType
		}
		return fieldValues("介质格式", medium, strings.Join(formats, "、"))
	case "partial_release_tag":
		return "本地文件标记为具体发行 " + r.ID + "，但曲表与该发行不完整对应"
	case "release_tag_mismatch", "mixed_release_tags":
		return fieldValues("文件中的发行编号", strings.Join(tags(e.Tracks, "mb_release"), "、"), r.ID)
	case "group_tag_mismatch":
		return fieldValues("发行组编号", strings.Join(tags(e.Tracks, "mb_release_group"), "、"), r.Group.ID)
	case "artist_tag_mismatch":
		ids := tags(e.Tracks, "mb_album_artist")
		if len(ids) == 0 {
			ids = tags(e.Tracks, "mb_artist")
		}
		var remote []string
		for _, a := range r.Artists {
			remote = append(remote, a.ArtistID)
		}
		return fieldValues("艺人编号", strings.Join(ids, "、"), strings.Join(remote, "、"))
	case "disc_tag_mismatch":
		var remote []string
		for _, m := range r.Media {
			remote = append(remote, m.DiscIDs...)
		}
		return fieldValues("光盘编号", strings.Join(tags(e.Tracks, "mb_disc"), "、"), strings.Join(remote, "、"))
	case "existing_link":
		if e.ExternalID != "" && e.ExternalID != r.ID {
			return fieldValues("已有发行对应", e.ExternalID, r.ID)
		}
		if e.ReleaseGroupMatchID != "" && e.ReleaseGroupMatchID != r.Group.ID {
			return fieldValues("已有发行组对应", e.ReleaseGroupMatchID, r.Group.ID)
		}
		return fieldValues("已有发行组对应", e.ExternalGroupID, r.Group.ID)
	case "pseudo_release":
		return "外部发行《" + selectedValue(r.Title) + "》标记为伪发行（Pseudo-Release）"
	case "incomplete_release":
		return "外部发行《" + selectedValue(r.Title) + "》的曲表不完整"
	case "missing_group":
		return "外部发行《" + selectedValue(r.Title) + "》缺少发行组编号"
	case "fingerprint_missing":
		return "本批文件没有可用于核对曲目的声纹录音结果"
	case "duration_missing":
		return "能同时读到本地和外部时长的曲目不足"
	case "inferred_positions":
		return "本地曲序来自推断，需要逐轨时长佐证"
	case "position_gap":
		return "本地保留的曲目未能按全局曲序连续对应外部曲表"
	case "position_conflict":
		return "多首本地曲目只能配到同一外部位置"
	case "suppressed":
		return "所选发行或所属发行组的对应已被标记为不再提出"
	}
	return "现有曲表与标识不足以确认所选发行《" + selectedValue(r.Title) + "》"
}

func (p partialMismatch) describe(snapshot MatchSnapshot) string {
	t, other := p.local, p.remote
	if t == nil {
		if other != nil && p.code == "position_conflict" {
			return fmt.Sprintf("外部第 %d 碟第 %d 首的位置重复", other.disc, other.position)
		}
		return ""
	}
	label := fmt.Sprintf("第 %d 碟第 %d 首《%s》", t.Disc, t.Position, selectedValue(t.Title))
	if other == nil {
		if p.code == "position_conflict" {
			return "本地" + label + "的位置重复"
		}
		return "本地" + label + "没有找到可核实的外部曲目"
	}
	rt := other.track
	switch p.code {
	case "position_conflict":
		return fmt.Sprintf("曲序不同：本地%s，外部第 %d 碟第 %d 首《%s》", label, other.disc, other.position, selectedValue(cmp.Or(rt.Title, rt.RecordingTitle)))
	case "overlapping_positions":
		return fmt.Sprintf("本地%s没有独立对应的外部位置，可配对的外部曲目（如第 %d 碟第 %d 首《%s》）也被其他本地曲目占用", label, other.disc, other.position, selectedValue(cmp.Or(rt.Title, rt.RecordingTitle)))
	case "track_title_mismatch", "title_mismatch":
		return fieldValues(fmt.Sprintf("第 %d 碟第 %d 首曲名", t.Disc, t.Position), observedName(t.Title, t.TitlePlaceholder), cmp.Or(rt.Title, rt.RecordingTitle))
	case "artist_mismatch":
		return fieldValues(label+"的曲目艺人", observedName(t.Artist, t.ArtistPlaceholder), credits(rt.Artists))
	case "duration_mismatch", "duration_missing", "duration_soft", "duration_outlier":
		local, remote := "未提供", "未提供"
		if t.DurationSeconds > 0 {
			local = fmt.Sprintf("%d 秒", t.DurationSeconds)
		}
		if rt.LengthMS != nil && *rt.LengthMS > 0 {
			remote = fmt.Sprintf("%g 秒", float64(*rt.LengthMS)/1000)
		}
		return label + "的时长：本地 " + local + "，外部 " + remote
	case "isrc_mismatch":
		return fieldValues(label+"的 ISRC", strings.Join(trackISRCs(*t), "、"), strings.Join(rt.ISRCs, "、"))
	case "recording_tag_mismatch":
		return fieldValues(label+"的录音编号", strings.Join(t.Identifiers["mb_recording"], "、"), rt.RecordingID)
	case "track_tag_mismatch":
		return fieldValues(label+"的曲目标识", strings.Join(t.Identifiers["mb_track"], "、"), rt.ID)
	case "acoustid_mismatch", "isrc_recording_mismatch":
		return fieldValues(label+"识别到的录音编号", strings.Join(slices.Sorted(maps.Keys(snapshot.RecordingIDs[t.ID])), "、"), rt.RecordingID)
	case "existing_link":
		return fieldValues(label+"已有的录音对应", t.ExternalID, rt.RecordingID)
	case "missing_recording":
		return label + "所配对的外部曲目缺少录音编号"
	case "inferred_positions":
		return label + "的本地曲序来自推断，" + (partialMismatch{"duration_mismatch", t, other}).describe(snapshot)
	case "suppressed":
		return label + "到外部录音 " + rt.RecordingID + " 的对应已被标记为不再提出"
	}
	return ""
}

// 整张核对按排序后的曲表对位。这里只解释已经判出的反证，不作新的匹配决定。
func selectedTrackReason(e catalog.CurationEvidence, c Candidate, code string, snapshot MatchSnapshot) string {
	if r := c.Recording; r != nil && len(e.Tracks) == 1 {
		t := e.Tracks[0]
		other := partialTrack{trackPosition: trackPosition{t.Disc, t.Position}, track: sources.Track{Title: r.Title, Artists: r.Artists, LengthMS: r.LengthMS, RecordingID: r.ID, ISRCs: r.ISRCs}}
		return (partialMismatch{code, &t, &other}).describe(snapshot)
	}
	if c.Release == nil {
		return ""
	}
	r := *c.Release
	numberMatch := exactNumberMatch(e, c.Method, r)
	r.Media, _ = matchMedia(r, len(e.DiscPositions()))
	tracks := partialAlbumTracks(r)
	slices.SortFunc(tracks, func(a, b partialTrack) int {
		return cmp.Or(cmp.Compare(a.disc, b.disc), cmp.Compare(a.position, b.position))
	})
	local := e.SortedTracks()
	for i := 0; i < min(len(local), len(tracks)); i++ {
		t, other := &local[i], &tracks[i]
		p := partialMismatch{code, t, other}
		switch code {
		case "duration_missing", "duration_mismatch", "duration_soft", "duration_outlier", "inferred_positions":
			known, within := compareLength(t.DurationSeconds, other.track.LengthMS)
			if code == "duration_missing" && !known || code == "inferred_positions" && t.PositionInferred && !within ||
				code != "duration_missing" && code != "inferred_positions" && known && (!within || !withinHardLength(t.DurationSeconds, *other.track.LengthMS)) {
				return p.describe(snapshot)
			}
		case "missing_recording":
			if other.track.RecordingID == "" {
				return p.describe(snapshot)
			}
		case "position_conflict":
			if i > 0 && t.Disc == local[i-1].Disc && t.Position == local[i-1].Position {
				p.remote = nil
				return p.describe(snapshot)
			}
			if i > 0 && other.trackPosition == tracks[i-1].trackPosition {
				p.local = nil
				return p.describe(snapshot)
			}
			if !t.PositionInferred && other.trackPosition != (trackPosition{t.Disc, t.Position}) {
				return p.describe(snapshot)
			}
		case "recording_tag_mismatch", "track_tag_mismatch", "isrc_mismatch", "acoustid_mismatch", "suppressed", "existing_link":
			_, conflicts := partialTrackRecording(e, *t, other.track, snapshot.RecordingIDs[t.ID], snapshot.Method)
			for _, bad := range conflicts {
				if code == "isrc_mismatch" && bad == code {
					_, strictLength := compareLength(t.DurationSeconds, other.track.LengthMS)
					if corroboratedISRCMismatch(numberMatch, strictLength, *t, cmp.Or(other.track.Title, other.track.RecordingTitle)) {
						continue
					}
				}
				if bad == code || code == "isrc_mismatch" && bad == "isrc_recording_mismatch" {
					p.code = bad
					return p.describe(snapshot)
				}
			}
		}
	}
	return ""
}
