package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
)

// OpenReadOnly는 백업용으로 DB를 읽기 전용으로 연다(PRD 6.12.2절).
// 파일을 만들거나 권한을 바꾸거나 쓰기 트랜잭션을 시작하거나 스키마를 만들지 않는다.
// meta의 network와 schema_version은 읽어서 확인만 하고, 없거나 다르면 오류다(네트워크 문구에는 값을 싣지 않는다).
func OpenReadOnly(path, network string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("DB 경로를 절대 경로로 바꾸지 못했다: %w", err)
	}
	db, err := openMode(abs, "ro")
	if err != nil {
		return nil, err
	}
	if err := checkReadOnly(context.Background(), db, network); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// openMode는 이미 있는 DB를 mode(ro 또는 rw)로 연다. 파일을 만들지 않는다(PRD 4.1절의 연결 설정).
func openMode(abs, mode string) (*sql.DB, error) {
	dsn := (&url.URL{
		Scheme:   "file",
		Path:     abs,
		RawQuery: "mode=" + mode + "&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)",
	}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("DB를 열지 못했다: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// PrepareBackupCopy는 VACUUM INTO로 만든 백업 사본을 읽기-쓰기로 한 번 열어 계정을 읽고,
// 사본을 WAL 모드로 바꾼 뒤 닫는다(PRD 4.1절, 6.12.2절). 서버용 Open과 달리 스키마를 만들지 않는다.
// 마지막 연결을 닫으면 -wal, -shm 파일은 지워진다.
func PrepareBackupCopy(ctx context.Context, path, network string) ([]Account, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("DB 경로를 절대 경로로 바꾸지 못했다: %w", err)
	}
	db, err := openMode(abs, "rw")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := checkReadOnly(ctx, db, network); err != nil {
		return nil, err
	}
	list, err := ListAccounts(ctx, db)
	if err != nil {
		return nil, err
	}
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&mode); err != nil {
		return nil, fmt.Errorf("사본을 WAL 모드로 바꾸지 못했다: %w", err)
	}
	if mode != "wal" {
		return nil, fmt.Errorf("사본을 WAL 모드로 바꾸지 못했다: journal_mode가 %q이다", mode)
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	return list, nil
}

func checkReadOnly(ctx context.Context, db *sql.DB, network string) error {
	var n int
	if err := db.QueryRowContext(ctx, hasMetaSQL).Scan(&n); err != nil {
		return fmt.Errorf("DB를 읽지 못했다: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("DB에 meta 표가 없다. 서버가 만든 watchdog.db가 아니다")
	}
	meta := map[string]string{}
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM meta`)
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
	if meta["network"] != network {
		return fmt.Errorf("이 DB는 WATCHDOG_NETWORK와 다른 네트워크용이다. 데이터 폴더를 확인한다")
	}
	if meta["schema_version"] != schemaVersion {
		return schemaVersionError(meta["schema_version"])
	}
	return nil
}
