package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type ReleaseDescription = ArtistBio

const ReleaseDescriptionRowsSQL = `SELECT release_id,operation_id,text,lang,'manual'::text AS source,
 NULL::text AS source_url,NULL::text AS license,NULL::text AS license_url,'[]'::jsonb AS citations
 FROM release_manual_descriptions
 UNION ALL SELECT release_id,operation_id,text,lang,source,source_url,license,license_url,citations
 FROM release_external_descriptions`

const CurrentReleaseGroupMBIDSQL = `SELECT COALESCE(rg.external_group_id,gm.external_id,'') FROM releases ` + curationReleaseLinkJoin + ` WHERE releases.id=`

func CurrentReleaseGroupMBID(ctx context.Context, q Queryer, id string) (string, error) {
	var mbid string
	err := q.QueryRowContext(ctx, CurrentReleaseGroupMBIDSQL+"$1", id).Scan(&mbid)
	return mbid, err
}

func (s *Store) releaseDescription(ctx context.Context, id string) (*ReleaseDescription, error) {
	var d ReleaseDescription
	var citations []byte
	err := s.database.QueryRowContext(ctx, `SELECT text,lang,source,source_url,license,license_url,citations FROM (`+ReleaseDescriptionRowsSQL+`) m
 WHERE release_id=$1 ORDER BY `+MediaRankSQL+` DESC LIMIT 1`, id).Scan(&d.Text, &d.Lang, &d.Source, &d.SourceURL, &d.License, &d.LicenseURL, &citations)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(citations, &d.Citations); err != nil {
		return nil, err
	}
	return &d, nil
}
