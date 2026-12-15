package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// รับเฉพาะ https://github.com/<owner>/<repo>
// Git รองรับ URL แบบอื่นด้วย เช่น file:// (อ่านไฟล์ในเครื่อง) และ ext:: (รันคำสั่ง) จึงต้องกันไว้
var repoURL = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// finding = รหัสที่เจอ 1 จุด
// gitleaks ส่ง Secret, Match, Author, Email มาด้วย แต่เราไม่รับเข้ามาเลย
type finding struct {
	Rule        string `json:"RuleID"`
	File        string `json:"File"`
	Line        int    `json:"StartLine"`
	Commit      string `json:"Commit"`
	Fingerprint string `json:"Fingerprint"`
}

func runScan() error {
	repos, err := parseRepos(env("REPOS", ""))
	if err != nil {
		return err
	}
	timeout, err := envDuration("SCAN_TIMEOUT", 5*time.Minute)
	if err != nil {
		return err
	}
	webhook, err := readWebhook()
	if err != nil {
		return err
	}
	for _, bin := range []string{"git", "gitleaks"} {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("program %q not found in PATH", bin)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := newPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := ensureSchema(ctx, pool, 10); err != nil {
		return err
	}

	// repo หนึ่งพัง ต้องไม่ทำให้ repo ที่เหลือไม่ได้สแกน
	failed := 0
	for _, repo := range repos {
		if ctx.Err() != nil {
			return errors.New("stopped before all repos were scanned")
		}
		if err := scanAndSave(ctx, pool, repo, timeout); err != nil {
			slog.Error("scan failed", "repo", repo, "err", err)
			failed++
		}
	}

	var notifyErr error
	if webhook != "" {
		if notifyErr = notifyNew(ctx, pool, webhook); notifyErr != nil {
			slog.Error("discord alert failed, will retry next run", "err", notifyErr)
		}
	}

	slog.Info("round done", "repos", len(repos), "failed", failed)
	if failed > 0 {
		return fmt.Errorf("%d of %d repos failed", failed, len(repos))
	}
	return notifyErr
}

func parseRepos(s string) ([]string, error) {
	var repos []string
	seen := map[string]bool{}
	for _, r := range strings.Split(s, ",") {
		r = strings.TrimSuffix(strings.TrimSpace(r), "/")
		if r == "" || seen[r] {
			continue
		}
		if !repoURL.MatchString(r) {
			return nil, fmt.Errorf("REPOS: %q is not allowed (use https://github.com/owner/repo)", r)
		}
		seen[r] = true
		repos = append(repos, r)
	}
	if len(repos) == 0 {
		return nil, errors.New("REPOS is empty (example: https://github.com/owner/repo1,https://github.com/owner/repo2)")
	}
	return repos, nil
}

func scanAndSave(ctx context.Context, pool *pgxpool.Pool, repo string, timeout time.Duration) error {
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO scans (repo, status) VALUES ($1, 'running') RETURNING id`, repo).Scan(&id); err != nil {
		return fmt.Errorf("create scan row: %w", err)
	}

	scanCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	slog.Info("scanning", "repo", repo, "timeout", timeout.String()) // repo ใหญ่ใช้เวลาเป็นนาที ต้องบอกว่ายังทำงานอยู่
	found, err := scanRepo(scanCtx, repo)
	newFound := 0
	if err == nil {
		newFound, err = saveFindings(ctx, pool, repo, found)
	}

	// บันทึกผลด้วย ctx ใหม่ เพราะตอนนี้ ctx เดิมอาจถูกยกเลิกไปแล้ว (SIGTERM)
	saveCtx, cancelSave := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSave()
	if err != nil {
		if _, dbErr := pool.Exec(saveCtx, `UPDATE scans SET status = 'failed', error = $2, finished_at = now() WHERE id = $1`, id, err.Error()); dbErr != nil {
			slog.Error("save failed status", "repo", repo, "err", dbErr)
		}
		return err
	}
	if _, err := pool.Exec(saveCtx, `UPDATE scans SET status = 'done', found = $2, new_found = $3, finished_at = now() WHERE id = $1`, id, len(found), newFound); err != nil {
		return fmt.Errorf("save scan result: %w", err)
	}
	slog.Info("scan done", "repo", repo, "found", len(found), "new", newFound, "ms", time.Since(started).Milliseconds())
	return nil
}

// scanRepo: clone ลงโฟลเดอร์ชั่วคราว → gitleaks อ่านทุก commit → ลบโฟลเดอร์ทิ้ง
func scanRepo(ctx context.Context, repo string) ([]finding, error) {
	dir, err := os.MkdirTemp("", "leakscan-") // เปลี่ยนที่ได้ด้วย env TMPDIR
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	// --bare = เอาแต่ประวัติ ไม่แตกไฟล์ออกมา
	// ผลพลอยได้: .gitleaks.toml ใน repo ที่ถูกสแกน จะสั่งให้ gitleaks มองข้ามรหัสไม่ได้
	src := filepath.Join(dir, "repo.git")
	if err := run(ctx, dir, "git", "clone", "--quiet", "--bare", "--", repo, src); err != nil {
		return nil, fmt.Errorf("git clone: %w", err)
	}

	report := filepath.Join(dir, "report.json")
	if err := run(ctx, dir, "gitleaks", "git", "--redact", "--no-banner", "--no-color", "--log-level", "error",
		"--exit-code", "0", "--report-format", "json", "--report-path", report, src); err != nil {
		return nil, fmt.Errorf("gitleaks: %w", err)
	}

	data, err := os.ReadFile(report)
	if err != nil {
		return nil, fmt.Errorf("read report: %w", err)
	}
	var all []finding
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("parse report: %w", err)
	}

	// บรรทัดเดียวมีรหัสหลายตัวได้ gitleaks จะรายงาน fingerprint ซ้ำ ให้นับเป็นจุดเดียว
	var found []finding
	seen := map[string]bool{}
	for _, f := range all {
		if !seen[f.Fingerprint] {
			seen[f.Fingerprint] = true
			found = append(found, f)
		}
	}
	return found, nil
}

// run เรียกโปรแกรมข้างนอกแบบแยก argument (ไม่ผ่าน shell จึงแทรกคำสั่งไม่ได้)
func run(ctx context.Context, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	// ส่ง env ให้เท่าที่ต้องใช้: git กับ gitleaks ไม่จำเป็นต้องเห็นรหัส db
	cmd.Env = append(safeEnv(),
		"HOME="+dir,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",    // repo ไม่มี/เป็น private: ให้ error เลย ไม่ต้องรอถามรหัส
		"GIT_ALLOW_PROTOCOL=https", // กัน redirect ไป protocol อื่น
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("stopped: %w", ctx.Err())
	}
	msg := strings.TrimSpace(stderr.String())
	if len(msg) > 300 {
		msg = strings.ToValidUTF8(msg[:300], "") + " [cut]"
	}
	return fmt.Errorf("%w: %s", err, msg)
}

func safeEnv() []string {
	var out []string
	for _, key := range []string{"PATH", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "NO_PROXY",
		"SYSTEMROOT", "TEMP", "TMP"} { // บรรทัดนี้สำหรับ Windows
		if v, ok := os.LookupEnv(key); ok {
			out = append(out, key+"="+v)
		}
	}
	return out
}

// saveFindings เก็บผลทั้งชุดใน transaction เดียว คืนจำนวนที่ไม่เคยเจอมาก่อน
func saveFindings(ctx context.Context, pool *pgxpool.Pool, repo string, found []finding) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("save findings: %w", err)
	}
	defer tx.Rollback(ctx)

	newFound := 0
	for _, f := range found {
		var isNew bool
		// xmax = 0 แปลว่าแถวนี้เพิ่งถูกเพิ่ม ไม่ใช่แถวเดิมที่ถูกอัปเดต
		err := tx.QueryRow(ctx, `
			INSERT INTO findings (repo, fingerprint, rule, file, line, commit_sha)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (repo, fingerprint) DO UPDATE SET last_seen = now()
			RETURNING xmax = 0`,
			repo, f.Fingerprint, f.Rule, f.File, f.Line, f.Commit).Scan(&isNew)
		if err != nil {
			return 0, fmt.Errorf("save findings: %w", err)
		}
		if isNew {
			newFound++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("save findings: %w", err)
	}
	return newFound, nil
}
