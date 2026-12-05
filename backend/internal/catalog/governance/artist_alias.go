package governance

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type artistAliasState struct {
	ID          string    `json:"id"`
	ArtistID    string    `json:"artist_id"`
	Name        string    `json:"name"`
	OperationID *string   `json:"operation_id"`
	CreatedAt   time.Time `json:"created_at"`
}

func ensureArtistAlias(ctx context.Context, tx *sql.Tx, artistID, name, operationID string) (*artistAliasState, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `WITH RECURSIVE `+artistgraph.NamesCTE+` SELECT EXISTS(SELECT FROM artist_names_selected WHERE spelling=$2)`, artistID, name).Scan(&exists); err != nil || exists {
		return nil, err
	}
	a := artistAliasState{ArtistID: artistID, Name: name, OperationID: &operationID}
	err := tx.QueryRowContext(ctx, `INSERT INTO artist_manual_aliases(artist_id,name,name_hash,operation_id)
 VALUES($1,$2,sha256(convert_to($2,'UTF8')),$3) RETURNING id,created_at`, artistID, name, operationID).Scan(&a.ID, &a.CreatedAt)
	return &a, err
}

func removeArtistAlias(ctx context.Context, tx *sql.Tx, artist artistIdentity, aliasID string) (*artistAliasState, error) {
	var a artistAliasState
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE `+artistgraph.FamilyCTE+` DELETE FROM artist_manual_aliases a
 USING artist_family f WHERE a.artist_id=f.id AND a.id=$2 RETURNING a.id,a.artist_id,a.name,a.operation_id,a.created_at`, artist.ID, aliasID).Scan(&a.ID, &a.ArtistID, &a.Name, &a.OperationID, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, operations.NotFound("alias_not_found", i18n.T("此艺人没有此手动添加的别名。", "This artist doesn't have this manually added alias."))
	}
	if err != nil {
		return nil, err
	}
	if a.Name == artist.Name {
		return nil, operations.Conflict("alias_in_use", i18n.T("请先更换此艺人的默认名称。", "Change this artist's default name first."))
	}
	return &a, nil
}

type ArtistAliasRequest struct {
	ArtistID         string `json:"-"`
	AliasID          string `json:"-"`
	ExpectedRevision int64  `json:"expected_revision"`
	Name             string `json:"name"`
}

func (r ArtistAliasRequest) Kind() string {
	if r.AliasID != "" {
		return operations.TypeArtistAliasRemove
	}
	return operations.TypeArtistAliasAdd
}

func (r *ArtistAliasRequest) Normalize() error {
	if err := validArtistRevision(r.ArtistID, r.ExpectedRevision); err != nil {
		return err
	}
	r.ArtistID = strings.ToLower(r.ArtistID)
	if r.AliasID != "" {
		if !uuid.Valid(r.AliasID) {
			return operations.Invalid("invalid_id", i18n.T("别名标识无效。", "The alias ID is invalid."))
		}
		r.AliasID = strings.ToLower(r.AliasID)
		return nil
	}
	name, err := NormalizeArtistName(r.Name)
	r.Name = name
	return err
}

func (r ArtistAliasRequest) Fingerprint() string {
	return operations.Fingerprint(struct {
		Kind, ArtistID, AliasID, Name string
		Revision                      int64
	}{r.Kind(), r.ArtistID, r.AliasID, r.Name, r.ExpectedRevision})
}

func (g *ArtistGovernance) AliasExecutor(request ArtistAliasRequest) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		if err := request.Normalize(); err != nil {
			return operations.Outcome{}, err
		}
		if err := lockArtistCatalog(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		artists, err := lockArtists(ctx, tx, request.ArtistID)
		if err != nil {
			return operations.Outcome{}, err
		}
		artist := artists[request.ArtistID]
		if err := checkArtist(artist, request.ExpectedRevision, false); err != nil {
			return operations.Outcome{}, err
		}
		before, after := emptyArtistState(), emptyArtistState()
		var alias *artistAliasState
		if request.AliasID == "" {
			if request.Name != artist.Name {
				alias, err = ensureArtistAlias(ctx, tx, artist.ID, request.Name, operationID)
			}
			if err == nil && alias == nil {
				return operations.Outcome{}, operations.Conflict("alias_exists", i18n.T("此艺人已有此名称。", "This artist already has this name."))
			}
			after.Alias = alias
		} else {
			alias, err = removeArtistAlias(ctx, tx, artist, request.AliasID)
			before.Alias = alias
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = incrementArtists(ctx, tx, []string{artist.ID}); err != nil {
			return operations.Outcome{}, err
		}
		if err = artistgraph.RefreshProfiles(ctx, tx, []string{artist.ID}); err != nil {
			return operations.Outcome{}, err
		}
		before.Artists = append(before.Artists, artist)
		artist.Revision++
		after.Artists = append(after.Artists, artist)
		after.Changes = artistChangeDescription{Kind: request.Kind(), Name: alias.Name}
		return operations.Outcome{TargetType: operations.TargetArtist, TargetID: artist.ID, ExpectedRevision: request.ExpectedRevision, ResultRevision: artist.Revision, Before: before, After: after,
			Response: map[string]any{"operation_id": operationID, "artist_id": artist.ID, "revision": artist.Revision, "alias_id": alias.ID, "name": alias.Name}}, nil
	}
}
