package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// defaultToolImageRoot keeps tool-produced image bytes in the user harness
// configuration area, never in the project workspace or its Git objects.
func defaultToolImageRoot() (string, error) {
	dir, err := security.ConfigDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tool-images"), nil
}

// SetToolImageRoot redirects artifact files in tests and embedded uses. It is
// not a public configuration knob; production uses defaultToolImageRoot.
func (db *DB) SetToolImageRoot(root string) {
	db.toolImageMu.Lock()
	db.toolImageRoot, db.toolImageErr = root, nil
	db.toolImageMu.Unlock()
}

func (db *DB) imageRoot() (string, error) {
	db.toolImageMu.Lock()
	root, err := db.toolImageRoot, db.toolImageErr
	db.toolImageMu.Unlock()
	if err != nil {
		return "", err
	}
	if root == "" {
		return "", domain.E(domain.CodeToolError, "tool image artifact directory is unavailable")
	}
	return root, nil
}

func validArtifactPart(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func imageExtension(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ""
	}
}

func validateToolImage(image storage.ToolImageInput) error {
	if len(image.Data) == 0 {
		return domain.E(domain.CodeInvalidArgument, "tool image is empty")
	}
	if len(image.Data) > provider.MaxImageBytes {
		return domain.E(domain.CodeResourceLimit, "tool image exceeds the 10 MiB per-image limit")
	}
	if image.Width <= 0 || image.Height <= 0 {
		return domain.E(domain.CodeInvalidArgument, "tool image dimensions must be positive")
	}
	if mediaType := provider.ImageMediaType(image.Data); mediaType == "" || mediaType != image.MediaType {
		return domain.E(domain.CodeInvalidArgument, "tool image media type does not match its file signature")
	}
	return nil
}

const toolImageStageGrace = 24 * time.Hour

// StageToolImage records a durable cleanup intent before writing artifact bytes.
// CommitInvocation turns the staged intent into an artifact row atomically.
func (db *DB) StageToolImage(ctx context.Context, runID, invocationID string, image storage.ToolImageInput) (storage.ToolImageArtifact, error) {
	if err := ctx.Err(); err != nil {
		return storage.ToolImageArtifact{}, err
	}
	if err := validateToolImage(image); err != nil {
		return storage.ToolImageArtifact{}, err
	}
	if !validArtifactPart(runID) || !validArtifactPart(invocationID) {
		return storage.ToolImageArtifact{}, domain.E(domain.CodeInvalidArgument, "run or invocation id is not safe for artifact storage")
	}
	ext := imageExtension(image.MediaType)
	if ext == "" {
		return storage.ToolImageArtifact{}, domain.E(domain.CodeInvalidArgument, "unsupported tool image media type")
	}
	root, err := db.imageRoot()
	if err != nil {
		return storage.ToolImageArtifact{}, err
	}
	id := domain.NewID("timg_")
	key := path.Join(runID, id+ext)
	final := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(final), 0o700); err != nil {
		return storage.ToolImageArtifact{}, fmt.Errorf("create tool image directory: %w", err)
	}
	now := db.now()
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO tool_image_staging(storage_key, run_id, invocation_id, started_at)
		VALUES(?, ?, ?, ?)`, key, runID, invocationID, formatTime(now)); err != nil {
		return storage.ToolImageArtifact{}, err
	}
	if err := db.writeStagedToolImage(ctx, key, final, image.Data); err != nil {
		// On normal I/O failure, clear the intent only after both names
		// have been removed. If the process dies, the intent stays durable.
		_ = db.RemoveStagedToolImage(context.WithoutCancel(ctx), storage.ToolImageArtifact{StorageKey: key})
		return storage.ToolImageArtifact{}, err
	}
	sum := sha256.Sum256(image.Data)
	return storage.ToolImageArtifact{
		ID: id, RunID: runID, InvocationID: invocationID, SHA256: hex.EncodeToString(sum[:]),
		MediaType: image.MediaType, Width: image.Width, Height: image.Height, SizeBytes: len(image.Data),
		StorageKey: key, Path: final, CreatedAt: now,
	}, nil
}

// Hold the SQLite writer only while completing the bounded local file write.
// This prevents the reaper from dropping an intent during a stalled write.
func (db *DB) writeStagedToolImage(ctx context.Context, key, final string, data []byte) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var staged bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tool_image_staging WHERE storage_key=?)`, key).Scan(&staged); err != nil {
		return err
	}
	if !staged {
		return domain.E(domain.CodeConflict, "tool image staging expired; retry the tool")
	}
	if err := writeArtifactFile(final, data); err != nil {
		return err
	}
	return tx.Commit()
}

func artifactTempName(final string) string { return final + ".staging" }

func writeArtifactFile(final string, data []byte) (err error) {
	tmpName := artifactTempName(final)
	tmp, err := os.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create staged tool image: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("protect staged tool image: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		return fmt.Errorf("write staged tool image: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("sync staged tool image: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close staged tool image: %w", err)
	}
	if err = os.Rename(tmpName, final); err != nil {
		return fmt.Errorf("commit staged tool image: %w", err)
	}
	committed = true
	return nil
}

func (db *DB) artifactPath(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return "", domain.E(domain.CodeCorrupt, "tool image storage key is invalid")
	}
	clean := path.Clean(key)
	if clean != key || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", domain.E(domain.CodeCorrupt, "tool image storage key escapes its root")
	}
	root, err := db.imageRoot()
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", domain.E(domain.CodeCorrupt, "tool image path escapes its root")
	}
	return full, nil
}

// queueExpiredImageStages retires old intents before any filesystem cleanup.
// A live run lease and the grace period protect in-flight invocations.
func (db *DB) queueExpiredImageStages(ctx context.Context) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.now()
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO tool_image_cleanup(storage_key)
		SELECT s.storage_key FROM tool_image_staging s
		WHERE s.started_at < ?
		  AND NOT EXISTS (SELECT 1 FROM run_leases l WHERE l.run_id=s.run_id AND l.expires_at > ?)
		  AND NOT EXISTS (SELECT 1 FROM tool_image_artifacts a WHERE a.storage_key=s.storage_key)`,
		formatTime(now.Add(-toolImageStageGrace)), formatTime(now)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_image_staging
		WHERE storage_key IN (SELECT storage_key FROM tool_image_cleanup)`); err != nil {
		return err
	}
	return tx.Commit()
}

// Drain only keys deleted by this database. Other workspaces share the image
// directory. A failed unlink remains queued for the next open or prune.
func (db *DB) cleanupImages(ctx context.Context) {
	if err := db.queueExpiredImageStages(ctx); err != nil {
		log.Printf("queue expired tool image staging: %v", err)
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT storage_key FROM tool_image_cleanup
    WHERE NOT EXISTS (SELECT 1 FROM tool_image_artifacts a WHERE a.storage_key=tool_image_cleanup.storage_key)`)
	if err != nil {
		log.Printf("read tool image cleanup queue: %v", err)
		return
	}
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			break
		}
		keys = append(keys, key)
	}
	_ = rows.Close()
	if err != nil || rows.Err() != nil {
		log.Printf("read tool image cleanup keys: %v", errors.Join(err, rows.Err()))
		return
	}
	if len(keys) == 0 {
		return
	}
	dir, err := db.imageRoot()
	if err != nil {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		log.Printf("open tool image cleanup directory: %v", err)
		return
	}
	defer func() { _ = root.Close() }()
	for _, key := range keys {
		run, file, ok := strings.Cut(key, "/")
		if !ok || !validArtifactPart(run) || !strings.HasPrefix(file, "timg_") || strings.ContainsAny(file, "/\\") {
			continue
		}
		localKey := filepath.FromSlash(key)
		if err := errors.Join(removeImageIfPresent(root.Remove, localKey), removeImageIfPresent(root.Remove, artifactTempName(localKey))); err != nil {
			log.Printf("tool image cleanup deferred: %v", err)
			continue
		}
		if _, err := db.sql.ExecContext(ctx, "DELETE FROM tool_image_cleanup WHERE storage_key=?", key); err != nil {
			log.Printf("acknowledge tool image cleanup: %v", err)
			return
		}
	}
}

func removeImageIfPresent(remove func(string) error, name string) error {
	if err := remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RemoveStagedToolImage abandons an uncommitted artifact. Never unlink a
// committed image, even if a caller repeats cleanup after an uncertain error.
func (db *DB) RemoveStagedToolImage(ctx context.Context, artifact storage.ToolImageArtifact) error {
	full, err := db.artifactPath(artifact.StorageKey)
	if err != nil {
		return err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM tool_image_staging WHERE storage_key=?`, artifact.StorageKey)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if err := errors.Join(removeImageIfPresent(os.Remove, full), removeImageIfPresent(os.Remove, artifactTempName(full))); err != nil {
		return err
	}
	return tx.Commit()
}

func scanToolImage(row *sql.Row, ref string, path ...string) (storage.ToolImageArtifact, error) {
	var artifact storage.ToolImageArtifact
	var created string
	err := row.Scan(&artifact.ID, &artifact.RunID, &artifact.InvocationID, &artifact.SHA256, &artifact.MediaType,
		&artifact.Width, &artifact.Height, &artifact.SizeBytes, &artifact.StorageKey, &created)
	if err != nil {
		return storage.ToolImageArtifact{}, mapErr(err, ref, path...)
	}
	artifact.CreatedAt, _ = parseTime(created)
	return artifact, nil
}

// ReadToolImage returns one scoped artifact after checking size and digest.
// The id-or-sha256 reference is resolved only within the requested run.
func (db *DB) ReadToolImage(ctx context.Context, runID, artifactRef string) (storage.ToolImageArtifact, []byte, error) {
	if strings.TrimSpace(artifactRef) == "" {
		return storage.ToolImageArtifact{}, nil, domain.E(domain.CodeInvalidArgument, "tool image artifact reference is required")
	}
	row := db.sql.QueryRowContext(ctx, `
		SELECT id, run_id, invocation_id, sha256, media_type, width, height, size_bytes, storage_key, created_at
		FROM tool_image_artifacts
		WHERE run_id = ? AND (id = ? OR sha256 = ?)
		ORDER BY created_at ASC, id ASC LIMIT 1`, runID, artifactRef, artifactRef)
	artifact, err := scanToolImage(row, artifactRef, db.path)
	if err != nil {
		return storage.ToolImageArtifact{}, nil, err
	}
	full, err := db.artifactPath(artifact.StorageKey)
	if err != nil {
		return artifact, nil, err
	}
	file, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return artifact, nil, domain.E(domain.CodeNotFound, "tool image artifact file is missing").WithRef(artifact.ID)
		}
		return artifact, nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, provider.MaxImageBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return artifact, nil, readErr
	}
	if closeErr != nil {
		return artifact, nil, closeErr
	}
	sum := sha256.Sum256(data)
	if len(data) != artifact.SizeBytes || hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return artifact, nil, domain.E(domain.CodeCorrupt, "tool image artifact file does not match its recorded digest").WithRef(artifact.ID)
	}
	return artifact, data, nil
}

func validStoredArtifact(artifact storage.ToolImageArtifact, runID, invocationID string) error {
	if artifact.RunID != runID || artifact.InvocationID != invocationID || artifact.ID == "" || artifact.StorageKey == "" || artifact.SHA256 == "" || artifact.MediaType == "" || artifact.Width <= 0 || artifact.Height <= 0 || artifact.SizeBytes <= 0 {
		return domain.E(domain.CodeInvalidArgument, "tool image artifact does not match its invocation")
	}
	return nil
}

func insertToolImageArtifacts(ctx context.Context, tx *sql.Tx, runID, invocationID string, artifacts []storage.ToolImageArtifact, now time.Time) error {
	for _, artifact := range artifacts {
		if err := validStoredArtifact(artifact, runID, invocationID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM tool_image_staging WHERE storage_key=? AND run_id=? AND invocation_id=?`,
			artifact.StorageKey, runID, invocationID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.E(domain.CodeConflict, "tool image staging expired; retry the tool")
		}
		created := artifact.CreatedAt
		if created.IsZero() {
			created = now
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO tool_image_artifacts(id, run_id, invocation_id, sha256, media_type, width, height, size_bytes, storage_key, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			artifact.ID, runID, invocationID, artifact.SHA256, artifact.MediaType, artifact.Width, artifact.Height, artifact.SizeBytes, artifact.StorageKey, formatTime(created)); err != nil {
			return err
		}
	}
	return nil
}
