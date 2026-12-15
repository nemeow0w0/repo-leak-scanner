package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ไฟล์หน้าเว็บถูกฝังเข้าไปในโปรแกรมตอน build
//
//go:embed web
var webFiles embed.FS

type scanRow struct {
	ID         int64      `json:"id"`
	Repo       string     `json:"repo"`
	Status     string     `json:"status"`
	Found      int        `json:"found"`
	NewFound   int        `json:"newFound"`
	Error      *string    `json:"error"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

type findingRow struct {
	ID        int64     `json:"id"`
	Repo      string    `json:"repo"`
	Rule      string    `json:"rule"`
	File      string    `json:"file"`
	Line      int       `json:"line"`
	Commit    string    `json:"commit"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
}

type server struct {
	pool  *pgxpool.Pool
	ready atomic.Bool // true เมื่อสร้างตารางเสร็จแล้ว
}

func runServe() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := newPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	static, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}

	s := &server{pool: pool}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /live", s.live)
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /api/scans", s.scans)
	mux.HandleFunc("GET /api/findings", s.findings)

	srv := &http.Server{
		Addr:              ":" + env("PORT", "8080"),
		Handler:           secureHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", srv.Addr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		if err := ensureSchema(ctx, pool, 0); err == nil {
			s.ready.Store(true)
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	slog.Info("SIGTERM received, shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cache-Control", "no-cache") // ให้ browser ถามก่อนเสมอ กันหน้าเก่าค้าง
		next.ServeHTTP(w, r)
	})
}

// GET /live : โปรแกรมยังไม่ค้าง (ไม่เกี่ยวกับ db)
func (s *server) live(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version})
}

// GET /health : พร้อมรับงาน (สร้างตารางแล้ว และต่อ db ได้)
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.pool.Ping(ctx); err != nil {
		slog.Warn("health: db ping failed", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// GET /api/scans : 50 รอบล่าสุด
func (s *server) scans(w http.ResponseWriter, r *http.Request) {
	list(w, r, s, `SELECT id, repo, status, found, new_found, error, started_at, finished_at
		FROM scans ORDER BY id DESC LIMIT 50`, pgx.RowToStructByPos[scanRow])
}

// GET /api/findings : 200 จุดล่าสุด
func (s *server) findings(w http.ResponseWriter, r *http.Request) {
	list(w, r, s, `SELECT id, repo, rule, file, line, commit_sha, first_seen, last_seen
		FROM findings ORDER BY id DESC LIMIT 200`, pgx.RowToStructByPos[findingRow])
}

func list[T any](w http.ResponseWriter, r *http.Request, s *server, sql string, scan pgx.RowToFunc[T]) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	rows, err := s.pool.Query(ctx, sql)
	if err == nil {
		var items []T
		if items, err = pgx.CollectRows(rows, scan); err == nil {
			writeJSON(w, http.StatusOK, items)
			return
		}
	}
	// รายละเอียดอยู่ใน log เท่านั้น ไม่ส่งให้คนที่เรียก
	slog.Error("query failed", "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "err", err)
	}
}
