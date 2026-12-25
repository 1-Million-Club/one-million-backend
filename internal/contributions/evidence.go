package contributions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

// Upload is a link for the app to upload one proof file.
type Upload struct {
	EvidenceID string
	Link       storage.Presigned
}

// CreateUpload makes an evidence row and an upload link bound to the file's
// type, size and SHA-256. A file this member has already uploaded is
// refused, unless the earlier upload never finished: then the same
// evidence id gets a fresh link.
func (s *Service) CreateUpload(ctx context.Context, memberID, mimeType string, size int64, sum []byte) (Upload, error) {
	if s.store == nil {
		return Upload{}, ErrStorageUnavailable
	}
	var (
		id, key, mime string
		dup           bool
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var uploaded, linked bool
		err := tx.QueryRow(ctx,
			`SELECT e.id, e.object_key, e.mime_type, e.uploaded_at IS NOT NULL,
			        EXISTS (SELECT 1 FROM contribution_evidence_link l WHERE l.evidence_id = e.id)
			 FROM evidence e WHERE e.member_id = $1 AND e.sha256 = $2 AND e.deleted_at IS NULL FOR UPDATE`, memberID, sum).
			Scan(&id, &key, &mime, &uploaded, &linked)
		switch {
		case err == nil:
			// An unfinished upload of the same file is reused.
			dup = uploaded || linked
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		// We deleted our copy, but it already proved an approved entry.
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM evidence e
			   JOIN contribution_evidence_link l ON l.evidence_id = e.id
			   JOIN contribution c ON c.id = l.contribution_id
			 WHERE e.member_id = $1 AND e.sha256 = $2 AND e.deleted_at IS NOT NULL AND c.status = 'approved')`,
			memberID, sum).Scan(&dup); err != nil || dup {
			return err
		}
		u, err := uuid.NewV7()
		if err != nil {
			return err
		}
		id, key, mime = u.String(), "evidence/"+u.String(), mimeType
		_, err = tx.Exec(ctx,
			`INSERT INTO evidence (id, member_id, object_key, mime_type, size_bytes, sha256, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, memberID, key, mime, size, sum, s.now())
		return err
	})
	if err != nil {
		return Upload{}, err
	}
	if dup {
		return Upload{}, ErrDuplicateFile
	}
	link, err := s.store.PresignPut(ctx, key, mime, size, sum, linkTTL)
	if err != nil {
		return Upload{}, err
	}
	return Upload{EvidenceID: id, Link: link}, nil
}

// ViewURL returns a short link to one of the member's own files.
func (s *Service) ViewURL(ctx context.Context, memberID, evidenceID string) (storage.Presigned, error) {
	if s.store == nil {
		return storage.Presigned{}, ErrStorageUnavailable
	}
	var key *string
	err := s.db.QueryRow(ctx,
		`SELECT object_key FROM evidence
		 WHERE id = $1 AND member_id = $2 AND deleted_at IS NULL AND uploaded_at IS NOT NULL`,
		evidenceID, memberID).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && key == nil) {
		return storage.Presigned{}, ErrNotFound
	}
	if err != nil {
		return storage.Presigned{}, err
	}
	return s.store.PresignGet(ctx, *key, linkTTL)
}

// confirmUploads checks each file belongs to the member, isn't deleted, and
// is in the bucket at the declared size, then marks it uploaded. It returns
// the PDFs that still need their text pulled out.
func (s *Service) confirmUploads(ctx context.Context, tx pgx.Tx, memberID string, ids []string) (pdfs []string, err error) {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var (
			key      *string
			mime     string
			size     int64
			uploaded bool
			hasText  bool
		)
		err := tx.QueryRow(ctx,
			`SELECT object_key, mime_type, size_bytes, uploaded_at IS NOT NULL, pdf_text IS NOT NULL
			 FROM evidence WHERE id = $1 AND member_id = $2 AND deleted_at IS NULL FOR UPDATE`, id, memberID).
			Scan(&key, &mime, &size, &uploaded, &hasText)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && key == nil) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if !uploaded {
			if s.store == nil {
				return nil, ErrStorageUnavailable
			}
			obj, err := s.store.Head(ctx, *key)
			if errors.Is(err, storage.ErrNotFound) {
				return nil, ErrEvidenceNotUploaded
			}
			if err != nil {
				return nil, err
			}
			if obj.Size != size {
				return nil, ErrEvidenceNotUploaded
			}
			if err := s.checkHash(ctx, id, *key, obj); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE evidence SET uploaded_at = $2 WHERE id = $1`, id, s.now()); err != nil {
				return nil, err
			}
		}
		if mime == "application/pdf" && !hasText {
			pdfs = append(pdfs, id)
		}
	}
	return pdfs, nil
}

// ErrEvidenceMismatch means the stored file isn't the one the app described.
var ErrEvidenceMismatch = httpx.NewError(http.StatusUnprocessableEntity, "evidence_mismatch",
	"The uploaded file doesn't match; upload it again")

// checkHash confirms the stored bytes have the SHA-256 the app declared, so
// the duplicate-file rule holds whatever the bucket enforces. It uses the
// bucket's checksum when there is one, and otherwise reads the file.
func (s *Service) checkHash(ctx context.Context, id, key string, obj storage.Object) error {
	var want []byte
	if err := s.db.QueryRow(ctx, `SELECT sha256 FROM evidence WHERE id = $1`, id).Scan(&want); err != nil {
		return err
	}
	got := obj.SHA256
	if got == nil {
		r, err := s.store.Open(ctx, key)
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		h := sha256.New()
		if _, err := io.Copy(h, io.LimitReader(r, maxFileBytes+1)); err != nil {
			return err
		}
		got = h.Sum(nil)
	}
	if !bytes.Equal(got, want) {
		s.log.WarnContext(ctx, "uploaded file doesn't match its declared hash", "evidenceId", id)
		return ErrEvidenceMismatch
	}
	return nil
}

// link attaches files to a contribution and stores the phone's OCR text on
// any that don't have it yet.
func (s *Service) link(ctx context.Context, tx pgx.Tx, memberID, contributionID string, ids []string, ocr string) error {
	for _, id := range ids {
		if _, err := tx.Exec(ctx,
			`INSERT INTO contribution_evidence_link (contribution_id, evidence_id, member_id, attached_at, actor_kind, by_member_id)
			 VALUES ($1, $2, $3, $4, 'member', $3) ON CONFLICT (contribution_id, evidence_id) DO NOTHING`,
			contributionID, id, memberID, s.now()); err != nil {
			return err
		}
		if ocr != "" {
			if _, err := tx.Exec(ctx,
				`UPDATE evidence SET device_ocr_text = $2 WHERE id = $1 AND device_ocr_text IS NULL`, id, ocr); err != nil {
				return err
			}
		}
	}
	return nil
}

// extractPDFs stores each PDF's text. Best effort, after the commit: a
// failure is logged and the entry is unaffected.
func (s *Service) extractPDFs(ctx context.Context, ids []string) {
	for _, id := range ids {
		if err := s.extractPDF(ctx, id); err != nil {
			s.log.WarnContext(ctx, "pdf text extraction failed", "evidenceId", id, "error", err)
		}
	}
}

func (s *Service) extractPDF(ctx context.Context, id string) error {
	if s.store == nil {
		return ErrStorageUnavailable
	}
	var key string
	if err := s.db.QueryRow(ctx, `SELECT object_key FROM evidence WHERE id = $1 AND object_key IS NOT NULL`, id).Scan(&key); err != nil {
		return err
	}
	r, err := s.store.Open(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	text, err := s.pdfText(ctx, io.LimitReader(r, 10<<20))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `UPDATE evidence SET pdf_text = $2 WHERE id = $1 AND pdf_text IS NULL`, id, text)
	return err
}

// maxPDFText caps what we keep from one PDF.
const maxPDFText = 200_000

// PDFToText runs poppler's pdftotext on a PDF.
func PDFToText(ctx context.Context, pdf io.Reader) (string, error) {
	f, err := os.CreateTemp("", "onemc-*.pdf")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := io.Copy(f, pdf); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", f.Name(), "-") //nolint:gosec // fixed program, our own temp path
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("pdftotext: %w", err)
	}
	text := out.String()
	if len(text) > maxPDFText {
		text = text[:maxPDFText]
	}
	// Postgres text can't hold NUL or broken UTF-8 (the cut above can split a character).
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), ""), nil
}
