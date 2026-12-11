package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	shardCount  = 2
	recentLimit = 25
)

type linkStore [shardCount]*sql.DB

type shortLink struct {
	Code        string    `json:"code"`
	Destination string    `json:"destination"`
	Path        string    `json:"path"`
	Shard       int       `json:"shard"`
	CreatedAt   time.Time `json:"created_at"`
}

type overview struct {
	Total   int64       `json:"total"`
	Shards  []shard     `json:"shards"`
	Links   []shortLink `json:"links"`
	Backend string      `json:"backend"`
}

type shard struct {
	ID    int   `json:"id"`
	Count int64 `json:"count"`
}

func prepareShard(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize schema setup when multiple backend instances start together.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(391820831)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS short_links (
			code VARCHAR(8) PRIMARY KEY,
			destination TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS short_links_recent ON short_links (created_at DESC, code DESC)`); err != nil {
		return err
	}
	return tx.Commit()
}

func shardFor(code string) int {
	hash := sha256.Sum256([]byte(code))
	return int(hash[0]) % shardCount
}

func (s linkStore) create(ctx context.Context, destination string) (shortLink, error) {
	for range 5 {
		var random [6]byte
		if _, err := rand.Read(random[:]); err != nil {
			return shortLink{}, err
		}
		code := base64.RawURLEncoding.EncodeToString(random[:])
		link := shortLink{Code: code, Destination: destination, Path: "/r/" + code, Shard: shardFor(code)}
		err := s[link.Shard].QueryRowContext(ctx, `
			INSERT INTO short_links (code, destination) VALUES ($1, $2)
			ON CONFLICT (code) DO NOTHING RETURNING created_at`,
			link.Code, link.Destination).Scan(&link.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return link, err
	}
	return shortLink{}, errors.New("could not allocate a unique code")
}

func (s linkStore) resolve(ctx context.Context, code string) (string, error) {
	var destination string
	err := s[shardFor(code)].QueryRowContext(ctx, "SELECT destination FROM short_links WHERE code = $1", code).Scan(&destination)
	return destination, err
}

func (s linkStore) dashboard(ctx context.Context) (overview, error) {
	result := overview{Shards: make([]shard, 0, shardCount), Links: make([]shortLink, 0, recentLimit)}
	for id, db := range s {
		links, count, err := recentLinks(ctx, db, id)
		if err != nil {
			return overview{}, fmt.Errorf("read shard %d: %w", id, err)
		}
		result.Shards = append(result.Shards, shard{ID: id, Count: count})
		result.Total += count
		result.Links = append(result.Links, links...)
	}
	slices.SortFunc(result.Links, func(a, b shortLink) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(b.Code, a.Code)
	})
	result.Links = result.Links[:min(len(result.Links), recentLimit)]
	return result, nil
}

func recentLinks(ctx context.Context, db *sql.DB, id int) ([]shortLink, int64, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT code, destination, created_at, count(*) OVER () FROM short_links
		ORDER BY created_at DESC, code DESC LIMIT $1`, recentLimit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var count int64
	var links []shortLink
	for rows.Next() {
		link := shortLink{Shard: id}
		if err := rows.Scan(&link.Code, &link.Destination, &link.CreatedAt, &count); err != nil {
			return nil, 0, err
		}
		link.Path = "/r/" + link.Code
		links = append(links, link)
	}
	return links, count, rows.Err()
}
