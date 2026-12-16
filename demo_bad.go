package main

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func searchRepo(ctx context.Context, conn *pgx.Conn, r *http.Request) (pgx.Rows, error) {
	name := r.URL.Query().Get("name")
	query := "SELECT repo FROM findings WHERE repo = '" + name + "'"
	return conn.Query(ctx, query)
}
