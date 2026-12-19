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

// StageToolImage atomically writes one image artifact file. Its database row
// is not durable until the file is passed to CommitInvocation; callers remove
// the staged file when that commit fails.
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
	if err := writeArtifactFile(final, image.Data); err != nil {
		return storage.ToolImageArtifact{}, err
	}
	sum := sha256.Sum256(image.Data)
	return storage.ToolImageArtifact{
		ID: id, RunID: runID, InvocationID: invocationID, SHA256: hex.EncodeToString(sum[:]),
		MediaType: image.MediaType, Width: image.Width, Height: image.Height, SizeBytes: len(image.Data),
		StorageKey: key, Path: final, CreatedAt: db.now(),
	}, nil
}

func writeArtifactFile(final string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(final), ".artifact-*")
	if err != nil {
		return fmt.Errorf("create staged tool image: %w", err)
	}
	tmpName := tmp.Name()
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

// Drain only keys deleted by this database. Other workspaces share the image
// directory. A failed unlink remains queued for the next open or prune.
func (db *DB) cleanupImages(ctx context.Context) {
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
		if err := root.Remove(filepath.FromSlash(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("tool image cleanup deferred: %v", err)
			continue
		}
		if _, err := db.sql.ExecContext(ctx, "DELETE FROM tool_image_cleanup WHERE storage_key=?", key); err != nil {
			log.Printf("acknowledge tool image cleanup: %v", err)
			return
		}
	}
}

// RemoveStagedToolImage rolls back a file whose invocation commit failed. A
// missing file is already rolled back and is not an error.
func (db *DB) RemoveStagedToolImage(_ context.Context, artifact storage.ToolImageArtifact) error {
	full, err := db.artifactPath(artifact.StorageKey)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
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
