// Package store는 SQLite DB를 열고 스키마를 만든다(PRD 4장).
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// DBFileName은 데이터 폴더 안의 DB 파일 이름이다.
const DBFileName = "watchdog.db"

// 이 판의 스키마 판 번호다.
const schemaVersion = "1"

//go:embed schema.sql
var schemaSQL string

// Store는 열린 DB다.
type Store struct {
	db      *sql.DB
	path    string
	version string
}

// Open은 path의 DB를 연다. 없으면 만들고 스키마를 넣는다.
func Open(path, network string) (*Store, error) {
	if network == "" {
		return nil, errors.New("네트워크가 비어 있다")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("DB 경로를 절대 경로로 바꾸지 못했다: %w", err)
	}
	path = abs
	// 파일이 없으면 0600으로 먼저 만들어 둔다.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("DB 파일을 만들거나 열지 못했다: %w", err)
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("DB 파일 권한을 0600으로 바꾸지 못했다: %w", err)
	}

	dsn := (&url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)",
	}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("DB를 열지 못했다: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.init(network); err != nil {
		db.Close()
		return nil, err
	}
	s.fixPerms()
	return s, nil
}

const hasMetaSQL = `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='meta'`

func (s *Store) init(network string) error {
	ctx := context.Background()
	var n int
	if err := s.db.QueryRowContext(ctx, hasMetaSQL).Scan(&n); err != nil {
		return fmt.Errorf("DB를 읽지 못했다: %w", err)
	}
	if n == 0 {
		var mode string
		if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&mode); err != nil {
			return fmt.Errorf("WAL 모드를 켜지 못했다: %w", err)
		}
		if mode != "wal" {
			return fmt.Errorf("WAL 모드를 켜지 못했다: journal_mode가 %q이다", mode)
		}
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("DB 트랜잭션을 시작하지 못했다: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	if err := conn.QueryRowContext(ctx, hasMetaSQL).Scan(&n); err != nil {
		return fmt.Errorf("DB를 읽지 못했다: %w", err)
	}
	if n == 0 {
		if err := s.create(ctx, conn, network); err != nil {
			return err
		}
	} else if err := s.check(ctx, conn, network); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return fmt.Errorf("DB 트랜잭션을 끝내지 못했다: %w", err)
	}
	committed = true
	return nil
}

func (s *Store) check(ctx context.Context, conn *sql.Conn, network string) error {
	meta := map[string]string{}
	rows, err := conn.QueryContext(ctx, `SELECT key, value FROM meta`)
	if err != nil {
		return fmt.Errorf("meta 표를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return err
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if got := meta["network"]; got != network {
		return fmt.Errorf("이 DB는 %s용이다. WATCHDOG_NETWORK(%s)와 다르다. 데이터 폴더를 확인한다", got, network)
	}
	if got := meta["schema_version"]; got != schemaVersion {
		return schemaVersionError(got)
	}
	s.version = meta["schema_version"]
	return nil
}

// schemaVersionError는 판이 다른 DB의 오류 문구를 만든다(PRD 4.1절). 서버용 Open과 읽기 전용 열기가 같이 쓴다.
func schemaVersionError(got string) error {
	return fmt.Errorf("DB의 schema_version이 %q이다. 이 판은 %q만 안다", got, schemaVersion)
}

func (s *Store) create(ctx context.Context, conn *sql.Conn, network string) error {
	if _, err := conn.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("스키마를 만들지 못했다: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, kv := range [][2]string{
		{"schema_version", schemaVersion},
		{"network", network},
		{"created_at", now},
	} {
		if _, err := conn.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES(?, ?)`, kv[0], kv[1]); err != nil {
			return fmt.Errorf("meta를 쓰지 못했다: %w", err)
		}
	}
	s.version = schemaVersion
	return nil
}

// fixPerms는 DB와 -wal, -shm 파일이 있으면 0600으로 맞춘다.
func (s *Store) fixPerms() {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := s.path + suffix
		if _, err := os.Stat(p); err == nil {
			_ = os.Chmod(p, 0o600)
		}
	}
}

// DB는 database/sql 핸들을 돌려준다.
func (s *Store) DB() *sql.DB { return s.db }

// SchemaVersion은 DB의 스키마 판 번호를 돌려준다.
func (s *Store) SchemaVersion() string { return s.version }

// Close는 DB를 닫는다.
func (s *Store) Close() error { return s.db.Close() }
