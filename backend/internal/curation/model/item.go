package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

var (
	ErrItemLimit     = errors.New("本项已超过用量上限")
	ErrItemCompleted = errors.New("本项已结束")
)

func taskKind(p curation.PendingItem) TaskKind {
	switch {
	case p.Kind == "rejudge":
		return Rejudge
	case p.Kind == "local_cleanup":
		return LocalCleanup
	case p.IsDescription():
		return DescriptionModel
	case p.ArtistWebGeneration != nil:
		return ArtistWeb
	case p.Kind == "release_match" || p.Kind == "recording_match":
		return SelectCandidate
	default:
		return VerifyEvidence
	}
}

func (kind TaskKind) UsesWebTools() bool { return kind == ArtistWeb || kind == DescriptionModel }

func artistAtLimit(calls int, tokens int64) bool {
	return calls >= curation.ArtistWebCallLimit || tokens >= curation.ArtistWebTokenLimit
}

// 准备好的证据和实际发送的候选保留在该项副本中。
func (s *Scheduler) prepareItem(ctx context.Context, actor string, matcher *program.ModelMatcher, p *curation.PendingItem) error {
	if p.IsDescription() {
		user, err := identity.EnabledUser(ctx, s.db, actor)
		if err != nil {
			return err
		}
		p.PreparedLanguages = []string{"zh", "en"}
		if user.Locale != nil && *user.Locale == i18n.En {
			p.PreparedLanguages = []string{"en", "zh"}
		}
		p.PreparedReferenceLinks, err = s.sources.DescriptionReferenceLinks(ctx, *p)
		return err
	}
	if p.Kind == "local_cleanup" {
		return nil
	}
	items := []curation.PendingItem{*p}
	if err := matcher.AnnotatePendingEvidence(ctx, items); err != nil {
		return err
	}

	*p = items[0]
	if !strings.HasPrefix(p.Kind, "verify_") {
		return nil
	}
	if p.Kind == "verify_name" {
		entries, err := s.writer.LoadCurationEvidence(ctx, []string{p.TargetID})
		if err != nil {
			return err
		}
		if e, ok := entries[p.TargetID]; ok && program.IdentityDigest(e) == p.IdentityDigest {
			p.PreparedLocal = program.PendingEvidence(e)
		}
	}
	proof, err := matcher.VerificationPlan(ctx, *p, curation.VerificationInput{})
	if err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) {
			switch failure.Code {
			case "item_stale", "already_linked", "no_evidence", "no_strong_evidence", "manual_structure", "nothing_to_apply", "source_disabled":
				return nil
			}
		}
		return err
	}
	p.PreparedVerification = &proof
	return nil
}

func (s *Scheduler) taskMessage(ctx context.Context, actor string, items []curation.PendingItem) (string, error) {
	matcher := program.NewModelMatcher(s.db, s.writer, s.sources)
	for i := range items {
		if err := s.prepareItem(ctx, actor, matcher, &items[i]); err != nil {
			return "", err
		}
	}
	return firstMessage(items)
}

func firstMessage(items []curation.PendingItem) (string, error) {
	rows := make([]json.RawMessage, 0, len(items))
	for _, p := range items {
		row, err := p.ModelMessageRow(string(taskKind(p)))
		if err != nil {
			return "", err
		}
		rows = append(rows, row)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return "", err
	}
	return "<roomusic-source type=\"curation_pending\" trust=\"untrusted\">\n" + string(data) + "\n</roomusic-source>", nil
}

func itemIDs(items []curation.PendingItem) []string {
	ids := make([]string, len(items))
	for i, p := range items {
		ids[i] = p.ID
	}
	return ids
}

type sourceFailures struct {
	count    int
	recovery time.Time
}

func (f *sourceFailures) record(recovery time.Time) {
	f.count++
	if recovery.After(f.recovery) {
		f.recovery = recovery
	}
}

func (f sourceFailures) retryAt(now time.Time, previous int) time.Time {
	if f.count == 0 {
		return time.Time{}
	}
	return curation.NextSourceRetry(now, f.recovery, previous)
}

func (s *Scheduler) itemCheckpoint(ctx context.Context, actor string, items []curation.PendingItem) error {
	for _, p := range items {
		point, err := s.writer.BeforeModelKind(ctx, actor, s.options.Now(), string(taskKind(p)))
		if err != nil {
			return err
		}
		if point.Reason != "" {
			return fmt.Errorf("%w: %s", ErrStopped, point.Reason)
		}
	}
	return nil
}
