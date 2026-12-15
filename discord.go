package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// readWebhook อ่าน URL จากไฟล์ที่ DISCORD_WEBHOOK_FILE ชี้ไป (ไม่ตั้ง = ไม่แจ้งเตือน)
// ใช้ไฟล์แทน env เพราะ env เห็นได้จาก docker inspect
func readWebhook() (string, error) {
	path := env("DISCORD_WEBHOOK_FILE", "")
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("DISCORD_WEBHOOK_FILE: %w", err)
	}
	hook := strings.TrimSpace(string(data))
	if u, err := url.Parse(hook); err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("DISCORD_WEBHOOK_FILE: content is not an https URL") // ไม่พิมพ์ค่าออกมา เพราะเป็นความลับ
	}
	return hook, nil
}

// notifyNew แจ้งเฉพาะรายการที่ยังไม่เคยแจ้ง ถ้าส่งไม่สำเร็จ รอบหน้าจะลองใหม่
func notifyNew(ctx context.Context, pool *pgxpool.Pool, webhook string) error {
	rows, err := pool.Query(ctx, `SELECT id, repo FROM findings WHERE notified_at IS NULL ORDER BY repo, id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var ids []int64
	var repos []string
	count := map[string]int{}
	for rows.Next() {
		var id int64
		var repo string
		if err := rows.Scan(&id, &repo); err != nil {
			return err
		}
		ids = append(ids, id)
		if count[repo] == 0 {
			repos = append(repos, repo)
		}
		count[repo]++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}

	// ส่งแค่จำนวนต่อ repo: ช่องแชทมีคนอื่นอ่านได้ จึงไม่บอกว่ารหัสอยู่ไฟล์ไหน
	var msg strings.Builder
	fmt.Fprintf(&msg, "🔑 เจอรหัสที่อาจหลุดใหม่ %d จุด\n", len(ids))
	for i, repo := range repos {
		if i == 15 { // Discord จำกัดข้อความละ 2000 ตัวอักษร
			fmt.Fprintf(&msg, "และอีก %d repo\n", len(repos)-i)
			break
		}
		fmt.Fprintf(&msg, "• %s: %d จุด\n", strings.TrimPrefix(repo, "https://github.com/"), count[repo])
	}
	if err := postDiscord(ctx, webhook, msg.String()); err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `UPDATE findings SET notified_at = now() WHERE id = ANY($1)`, ids)
	return err
}

func postDiscord(ctx context.Context, webhook, content string) error {
	body, err := json.Marshal(map[string]any{
		"content":          content,
		"allowed_mentions": map[string]any{"parse": []string{}}, // กันชื่อ repo ไป tag คนทั้งห้อง
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return errors.New("build discord request failed")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// error ของ Go มี URL เต็มติดมาด้วย ต้องตัดออกก่อน ไม่งั้น webhook จะหลุดลง log
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("post to discord: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("discord returned %d", resp.StatusCode)
	}
	return nil
}
