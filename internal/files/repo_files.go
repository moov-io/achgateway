package files

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/moov-io/base/telemetry"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
)

type Repository interface {
	Record(ctx context.Context, file AcceptedFile) error
	Cleanup(ctx context.Context, file AcceptedFile) error
	Cancel(ctx context.Context, fileID string) error
	Exists(ctx context.Context, fileID string) (bool, error)
}

func NewRepository(db *sql.DB) Repository {
	if db == nil {
		return &MockRepository{}
	}
	return &sqlRepository{db: db}
}

func NewSpannerRepository(client *spanner.Client) Repository {
	if client == nil {
		return &MockRepository{}
	}
	return &spannerRepository{client: client}
}

type sqlRepository struct {
	db *sql.DB
}

func (r *sqlRepository) Record(ctx context.Context, file AcceptedFile) error {
	ctx, span := telemetry.StartSpan(ctx, "files-record", trace.WithAttributes(
		attribute.String("achgateway.file_id", file.FileID),
		attribute.String("achgateway.database", "mysql"),
	))
	defer span.End()

	qry := `INSERT INTO files (file_id, shard_key, hostname, accepted_at) VALUES (?,?,?,?);`
	_, err := r.db.ExecContext(ctx, qry,
		file.FileID,
		file.ShardKey,
		file.Hostname,
		file.AcceptedAt,
	)
	if err != nil {
		return fmt.Errorf("recording file failed: %w", err)
	}
	return nil
}

func (r *sqlRepository) Cleanup(ctx context.Context, file AcceptedFile) error {
	ctx, span := telemetry.StartSpan(ctx, "files-cleanup", trace.WithAttributes(
		attribute.String("achgateway.file_id", file.FileID),
		attribute.String("achgateway.database", "sql"),
	))
	defer span.End()

	qry := `DELETE FROM files WHERE file_id = ? AND shard_key = ?;`
	_, err := r.db.ExecContext(ctx, qry,
		file.FileID,
		file.ShardKey,
	)
	if err != nil {
		return fmt.Errorf("cleaning up fileID record: %w", err)
	}
	return nil
}

func (r *sqlRepository) Cancel(ctx context.Context, fileID string) error {
	ctx, span := telemetry.StartSpan(ctx, "files-cancel", trace.WithAttributes(
		attribute.String("achgateway.file_id", fileID),
		attribute.String("achgateway.database", "mysql"),
	))
	defer span.End()

	qry := `UPDATE files SET canceled_at = ? WHERE file_id = ? AND canceled_at IS NULL;`
	_, err := r.db.ExecContext(ctx, qry,
		// SET
		time.Now().In(time.UTC),
		// WHERE
		fileID,
	)
	if err != nil {
		return fmt.Errorf("saving file cancellation failed: %w", err)
	}
	return nil
}

func (r *sqlRepository) Exists(ctx context.Context, fileID string) (bool, error) {
	ctx, span := telemetry.StartSpan(ctx, "files-exists", trace.WithAttributes(
		attribute.String("achgateway.file_id", fileID),
		attribute.String("achgateway.database", "mysql"),
	))
	defer span.End()

	var count int
	qry := `SELECT COUNT(1) FROM files WHERE file_id = ?;`
	err := r.db.QueryRowContext(ctx, qry, fileID).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("looking up file failed: %w", err)
	}
	return count > 0, nil
}

type spannerRepository struct {
	client *spanner.Client
}

func (r *spannerRepository) Record(ctx context.Context, file AcceptedFile) error {
	ctx, span := telemetry.StartSpan(ctx, "files-record", trace.WithAttributes(
		attribute.String("achgateway.file_id", file.FileID),
		attribute.String("achgateway.database", "spanner"),
	))
	defer span.End()

	m := spanner.Insert("files",
		[]string{"file_id", "shard_key", "hostname", "accepted_at"},
		[]interface{}{file.FileID, file.ShardKey, file.Hostname, file.AcceptedAt},
	)
	_, err := r.client.Apply(ctx, []*spanner.Mutation{m})
	if err != nil {
		return fmt.Errorf("recording file failed: %w", err)
	}
	return nil
}

func (r *spannerRepository) Cleanup(ctx context.Context, file AcceptedFile) error {
	ctx, span := telemetry.StartSpan(ctx, "files-cleanup", trace.WithAttributes(
		attribute.String("achgateway.file_id", file.FileID),
		attribute.String("achgateway.database", "spanner"),
	))
	defer span.End()

	m := spanner.Delete("files", spanner.Key{file.FileID})

	_, err := r.client.Apply(ctx, []*spanner.Mutation{m})
	if err != nil {
		return fmt.Errorf("cleanup of files record failed: %w", err)
	}
	return nil
}

func (r *spannerRepository) Cancel(ctx context.Context, fileID string) error {
	ctx, span := telemetry.StartSpan(ctx, "files-cancel", trace.WithAttributes(
		attribute.String("achgateway.file_id", fileID),
		attribute.String("achgateway.database", "spanner"),
	))
	defer span.End()

	m := spanner.Update("files",
		[]string{"file_id", "canceled_at"},
		[]interface{}{fileID, time.Now().In(time.UTC)},
	)
	_, err := r.client.Apply(ctx, []*spanner.Mutation{m})
	// Missing rows are a no-op so cancel-before-receive matches MySQL's 0-row UPDATE.
	if spanner.ErrCode(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("saving file cancellation failed: %w", err)
	}
	return nil
}

func (r *spannerRepository) Exists(ctx context.Context, fileID string) (bool, error) {
	ctx, span := telemetry.StartSpan(ctx, "files-exists", trace.WithAttributes(
		attribute.String("achgateway.file_id", fileID),
		attribute.String("achgateway.database", "spanner"),
	))
	defer span.End()

	_, err := r.client.Single().ReadRow(ctx, "files", spanner.Key{fileID}, []string{"file_id"})
	if spanner.ErrCode(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("looking up file failed: %w", err)
	}
	return true, nil
}
