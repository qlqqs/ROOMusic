package curation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"net/url"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type ReleaseArtworkSource struct {
	Source     string `json:"source"`
	RootID     string `json:"root_id,omitempty"`
	Path       string `json:"path,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Kind       string `json:"kind,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
}

type ReleaseAttachment struct {
	RootID       string `json:"root_id"`
	Path         string `json:"path"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	ThumbnailURL string `json:"thumbnail_url"`
}

type ReleaseAttachments struct {
	ReleaseID  string              `json:"release_id"`
	Revision   int64               `json:"revision"`
	ManualRef  *string             `json:"manual_ref"`
	ManualPath *string             `json:"manual_path"`
	Items      []ReleaseAttachment `json:"items"`
}

func (w *Writer) ReleaseAttachments(ctx context.Context, id string) (ReleaseAttachments, error) {
	out := ReleaseAttachments{ReleaseID: id, Items: []ReleaseAttachment{}}
	rows, err := w.db.QueryContext(ctx, `SELECT r.edit_revision,c.value->>'ref',o.after_state#>>'{artwork_source,path}',r.source_root_id,a.relative_path,a.width,a.height
 FROM releases r JOIN (`+catalog.VisibleReleaseIDsSQL+`) visible USING(id)
 LEFT JOIN release_corrections c ON c.release_id=r.id AND c.field='artwork'
 LEFT JOIN operations o ON o.id=c.operation_id
 LEFT JOIN release_attachments a ON a.release_id=r.id AND a.kind='image'
 WHERE r.id=$1 ORDER BY a.relative_path COLLATE "C"`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var root, path *string
		var width, height *int
		if err := rows.Scan(&out.Revision, &out.ManualRef, &out.ManualPath, &root, &path, &width, &height); err != nil {
			return out, err
		}
		if path != nil && root != nil {
			out.Items = append(out.Items, ReleaseAttachment{*root, *path, *width, *height, "/api/v1/library-roots/" + *root + "/image?path=" + url.QueryEscape(*path)})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.Revision == 0 {
		return out, releaseNotFound()
	}
	return out, nil
}

func releaseNotFound() error {
	return operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
}

func invalidArtworkSource() error {
	return operations.Invalid("invalid_input", i18n.T("请选择该发行的图片附件，或提供封面来源和外部编号。", "Select an image attached to this release or provide a cover source and external ID."))
}
func invalidArtworkImage() error {
	return operations.Invalid("invalid_input", i18n.T("请提供 16 MiB 以内、可读取的 JPEG、PNG 或 WebP 图片。", "Provide a readable JPEG, PNG, or WebP image no larger than 16 MiB."))
}

func (s ReleaseArtworkSource) target() (sources.CoverTarget, error) {
	if s.RootID != "" || s.Path != "" {
		return sources.CoverTarget{}, invalidArtworkSource()
	}
	if s.Provider == "coverartarchive" && (s.Kind == "release" || s.Kind == "release_group") && uuid.Valid(s.ExternalID) {
		return sources.CoverTarget{Kind: s.Kind, ID: s.ExternalID}, nil
	}
	if strings.HasPrefix(s.Provider, "plugin:") && s.Kind == "album" && strings.TrimSpace(s.ExternalID) != "" && !strings.Contains(s.ExternalID, "://") {
		return sources.CoverTarget{Kind: "release", AlbumID: s.ExternalID}, nil
	}
	return sources.CoverTarget{}, invalidArtworkSource()
}

func (w *Writer) fetchExternalCover(ctx context.Context, id string, gate *Sources, s ReleaseArtworkSource) ([]byte, error) {
	target, err := s.target()
	if err != nil {
		return nil, err
	}
	var exists bool
	if err = w.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM ("+catalog.VisibleReleaseIDsSQL+") visible WHERE id=$1)", id).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, releaseNotFound()
	}
	finder, ok := gate.CoverFinder(s.Provider)
	if !ok {
		return nil, invalidArtworkSource()
	}
	images, err := finder.Covers(ctx, target)
	if err != nil {
		return nil, externalCoverError(err)
	}
	front := sources.FrontImage(images)
	if front.ID == "" || (front.Echo != nil && front.Echo.AlbumID != "" && target.AlbumID != "" && front.Echo.AlbumID != target.AlbumID) {
		return nil, externalCoverError(sources.ErrNotFound)
	}
	if strings.HasPrefix(s.Provider, "plugin:") {
		data, err := gate.PluginImage(ctx, s.Provider, front.URL)
		return data, externalCoverError(err)
	}
	file, err := finder.FrontCover(ctx, target)
	return file.Data, externalCoverError(err)
}

func externalCoverError(err error) error {
	if errors.Is(err, sources.ErrNotFound) {
		return operations.NotFound("cover_not_found", i18n.T("此来源没有正封面。", "No front cover is available from this source."))
	}
	return err
}

// decodeCover 完整解码一次确认图片可读，再把图片交给 use；use 为 nil 时只做校验。
func decodeCover(ctx context.Context, data []byte, use func(image.Image) error) (image.Config, error) {
	mime, err := artwork.ValidateImage(data)
	if err != nil || mime == "image/gif" {
		return image.Config{}, invalidArtworkImage()
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return image.Config{}, invalidArtworkImage()
	}
	err = imagefit.Decode(ctx, bytes.NewReader(data), cfg, func(img image.Image) error {
		if use == nil {
			return nil
		}
		return use(img)
	})
	if errors.Is(err, imagefit.ErrUndecodable) {
		return cfg, invalidArtworkImage()
	}
	return cfg, err
}

type ExternalCoverPreview struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	MIME   string `json:"mime"`
	Data   []byte `json:"preview"`
}

func (w *Writer) PreviewExternalCover(ctx context.Context, id string, gate *Sources, s ReleaseArtworkSource) (ExternalCoverPreview, error) {
	data, err := w.fetchExternalCover(ctx, id, gate, s)
	if err != nil {
		return ExternalCoverPreview{}, err
	}
	var mime string
	var preview []byte
	cfg, err := decodeCover(ctx, data, func(img image.Image) (err error) {
		mime, preview, err = imagefit.Encode(img, 1024, true)
		return err
	})
	return ExternalCoverPreview{cfg.Width, cfg.Height, mime, preview}, err
}

type AttachmentReader func(context.Context, *sql.Tx, string, string) ([]byte, error)

type ReleaseArtworkResult struct {
	ReleaseID   string                  `json:"release_id"`
	Revision    int64                   `json:"revision"`
	OperationID string                  `json:"operation_id"`
	Artwork     *catalog.ReleaseArtwork `json:"artwork"`
	ManualRef   *string                 `json:"manual_ref"`
}

func (w *Writer) ChangeReleaseArtwork(ctx context.Context, id string, revision int64, s ReleaseArtworkSource, upload []byte, read AttachmentReader, gate *Sources, spec operations.Spec) (operations.Result, error) {
	if revision < 1 {
		return operations.Result{}, operations.Invalid("invalid_input", i18n.T("版本号无效。", "The revision number is invalid."))
	}
	var hash string
	switch s.Source {
	case "upload":
		hash = fmt.Sprintf("%x", sha256.Sum256(upload))
	case "attachment":
		if !uuid.Valid(s.RootID) || s.Path == "" || s.Kind != "" || s.Provider != "" || s.ExternalID != "" {
			return operations.Result{}, invalidArtworkSource()
		}
	case "external":
		if _, err := s.target(); err != nil {
			return operations.Result{}, err
		}
	case "clear":
	default:
		return operations.Result{}, invalidArtworkSource()
	}
	spec.Type = operations.TypeReleaseCorrection
	spec.Fingerprint = operations.Fingerprint(map[string]any{"action": "release_artwork", "id": id, "revision": revision, "source": s, "hash": hash})
	data := upload
	if s.Source == "external" || s.Source == "attachment" {
		// 取图和读文件都不占写事务与目录写锁；同键重试先读收据，正式写入时再次核验。
		tx, err := w.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return operations.Result{}, err
		}
		replay, err := operations.ReplayInTx(ctx, tx, spec)
		if err == nil && !replay.Replayed && s.Source == "attachment" {
			data, err = readReleaseAttachment(ctx, tx, read, id, s)
		}
		tx.Rollback()
		if err != nil || replay.Replayed {
			return replay, err
		}
		if s.Source == "external" {
			if data, err = w.fetchExternalCover(ctx, id, gate, s); err != nil {
				return operations.Result{}, err
			}
		}
	}
	if s.Source != "clear" {
		if _, err := decodeCover(ctx, data, nil); err != nil {
			return operations.Result{}, err
		}
	}
	var written string
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		var manualRef *string
		save := func(ctx context.Context, tx *sql.Tx) (string, error) {
			if s.Source == "clear" {
				return "", nil
			}
			if s.Source == "attachment" {
				// 锁内只核对图片仍属于这个发行，文件已在锁外读取并解码。
				if err := checkReleaseAttachment(ctx, tx, id, s); err != nil {
					return "", err
				}
			}
			stored, err := w.artworks.Describe(data)
			if err != nil {
				return "", err
			}
			changed, err := w.artworks.WriteIfChanged(ctx, tx, data, stored)
			if err != nil {
				return "", err
			}
			if changed {
				written = stored.Key
			}
			manualRef = &stored.Key
			return stored.Key, nil
		}
		req := governance.CorrectionRequest{ReleaseID: id, ExpectedRevision: revision, BindArtwork: w.artworks.BindManualRef}
		out, err := governance.ReleaseArtworkExecutor(req, s, save)(ctx, tx, op)
		if err != nil {
			return out, err
		}
		covers, err := catalog.NewStore(tx).ReleaseArtworks(ctx, []string{id})
		if err != nil {
			return out, err
		}
		out.Response = ReleaseArtworkResult{id, out.ResultRevision, op, covers[id], manualRef}
		return out, nil
	})
	if err != nil && written != "" {
		err = errors.Join(err, w.artworks.Discard(context.WithoutCancel(ctx), w.db, written))
	}
	return result, err
}

func checkReleaseAttachment(ctx context.Context, tx *sql.Tx, id string, s ReleaseArtworkSource) error {
	var belongs bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM releases r JOIN release_attachments a ON a.release_id=r.id WHERE r.id=$1 AND r.source_root_id=$2 AND a.relative_path=$3 AND a.kind='image')`, id, s.RootID, s.Path).Scan(&belongs)
	if err != nil {
		return err
	}
	if !belongs {
		return invalidArtworkSource()
	}
	return nil
}

func readReleaseAttachment(ctx context.Context, tx *sql.Tx, read AttachmentReader, id string, s ReleaseArtworkSource) ([]byte, error) {
	if err := checkReleaseAttachment(ctx, tx, id, s); err != nil {
		return nil, err
	}
	data, err := read(ctx, tx, s.RootID, s.Path)
	if err != nil {
		return nil, invalidArtworkImage()
	}
	return data, nil
}

// ReleaseCorrectionOperations 在撤销人工封面后按所有关联清理被撤下的文件。
func (w *Writer) ReleaseCorrectionOperations() operations.Kind {
	return governance.CorrectionOperationsWithArtwork(w.discardArtwork)
}
