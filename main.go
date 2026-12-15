// repo-leak-scanner: สแกนหารหัสลับที่หลุดใน Git repo แล้วเก็บผล (แบบปิดบังรหัส) ลง Postgres
//
// โปรแกรมเดียว เลือกโหมดด้วยคำแรกที่ส่งให้:
//
//	repo-leak-scanner scan     สแกนทุก repo ใน REPOS 1 รอบแล้วจบ (exit 1 ถ้ามี repo ที่สแกนไม่สำเร็จ)
//	repo-leak-scanner serve    เปิดหน้าเว็บ + API ดูผล (รันค้างตลอด)
//	repo-leak-scanner health   ถาม /health ของ serve ที่รันอยู่ในเครื่องเดียวกัน (exit 0 = ปกติ)
//	repo-leak-scanner version  แสดงเวอร์ชัน
package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// version ใส่ค่าได้ตอน build: go build -ldflags "-X main.version=abc123"
var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if len(os.Args) != 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "scan":
		err = runScan()
	case "serve":
		err = runServe()
	case "health":
		err = runHealth()
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}

	if err != nil {
		slog.Error("exit with error", "cmd", os.Args[1], "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: repo-leak-scanner <scan|serve|health|version>")
}

func runHealth() error {
	url := "http://127.0.0.1:" + env("PORT", "8080") + "/health"
	client := &http.Client{Timeout: 2 * time.Second}

	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %d", url, resp.StatusCode)
	}
	return nil
}

// env อ่านค่า env ถ้าไม่ได้ตั้งไว้ ใช้ค่า def แทน
func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envDuration อ่าน env ที่เป็นระยะเวลา เช่น "30s", "5m"
func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s=%q is not a valid duration (example: 30s, 5m)", key, v)
	}
	return d, nil
}
