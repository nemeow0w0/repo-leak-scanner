package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newPool ต่อ Postgres โดยอ่าน PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE จาก env
func newPool(ctx context.Context) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, fmt.Errorf("read PG* env: %w", err)
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	cfg.MaxConns = 5
	return pgxpool.NewWithConfig(ctx, cfg)
}

// กุญแจกัน scan กับ serve สร้างตารางพร้อมกัน
const schemaLockID = 7271

// ตาราง findings ตั้งใจไม่มีช่องสำหรับเก็บตัวรหัส: ถ้า db หลุด รหัสต้องไม่หลุดตาม
var schema = []string{
	`CREATE TABLE IF NOT EXISTS scans (
		id          bigserial   PRIMARY KEY,
		repo        text        NOT NULL,
		status      text        NOT NULL CHECK (status IN ('running', 'done', 'failed')),
		found       int         NOT NULL DEFAULT 0,
		new_found   int         NOT NULL DEFAULT 0,
		error       text,
		started_at  timestamptz NOT NULL DEFAULT now(),
		finished_at timestamptz
	)`,
	`CREATE TABLE IF NOT EXISTS findings (
		id          bigserial   PRIMARY KEY,
		repo        text        NOT NULL,
		fingerprint text        NOT NULL,
		rule        text        NOT NULL,
		file        text        NOT NULL,
		line        int         NOT NULL,
		commit_sha  text        NOT NULL,
		first_seen  timestamptz NOT NULL DEFAULT now(),
		last_seen   timestamptz NOT NULL DEFAULT now(),
		notified_at timestamptz,
		UNIQUE (repo, fingerprint)
	)`,
	`CREATE INDEX IF NOT EXISTS scans_started ON scans (started_at DESC)`,
}

// ensureSchema สร้างตาราง ลองใหม่ทุก 3 วิจนกว่า db จะพร้อม (maxTries = 0 คือไม่จำกัด)
func ensureSchema(ctx context.Context, pool *pgxpool.Pool, maxTries int) error {
	for try := 1; ; try++ {
		err := createSchema(ctx, pool)
		if err == nil {
			slog.Info("db ready")
			return nil
		}
		if maxTries > 0 && try >= maxTries {
			return fmt.Errorf("db not ready after %d tries: %w", try, err)
		}
		slog.Warn("db not ready, retry in 3s", "try", try, "err", err)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func createSchema(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", schemaLockID); err != nil {
		return err
	}
	for _, stmt := range schema {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
