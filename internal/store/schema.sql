CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
-- 행: schema_version='1', network='regtest'|'testnet4'|'mainnet', created_at

CREATE TABLE auth_password (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  password_hash TEXT NOT NULL,   -- PHC 문자열 $argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY,   -- SHA-256(토큰)의 소문자 16진수
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE rpc_settings (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  host         TEXT NOT NULL,    -- 127.0.0.1, localhost, ::1 가운데 하나
  port         INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
  auth_mode    TEXT NOT NULL CHECK (auth_mode IN ('userpass', 'cookie')),
  username     TEXT,
  password_enc TEXT,             -- 'v1:' + base64(nonce 12바이트 || 암호문), AAD 'rpc_password'
  cookie_file  TEXT,
  updated_at   TEXT NOT NULL
);

CREATE TABLE tor_settings (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  enabled    INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  onion_host TEXT,               -- 영문 소문자와 2~7로 된 56자 + '.onion'
  updated_at TEXT NOT NULL
);

CREATE TABLE notify_settings (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  enabled       INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  bot_token_enc TEXT,            -- AAD 'telegram_token'
  chat_id       TEXT,
  times         TEXT NOT NULL DEFAULT '07:00',  -- 쉼표로 나눈 HH:MM, 1~4개
  last_slot     TEXT,            -- 마지막으로 처리한 회차 'YYYY-MM-DD HH:MM'(서버 현지 시각)
  updated_at    TEXT NOT NULL
);

CREATE TABLE notify_log (
  id          INTEGER PRIMARY KEY,
  created_at  TEXT NOT NULL,
  kind        TEXT NOT NULL CHECK (kind IN ('scheduled', 'test')),
  slot        TEXT,
  attempts    INTEGER NOT NULL,
  result      TEXT NOT NULL CHECK (result IN ('sent', 'failed', 'cancelled')),
  error_kind  TEXT,              -- network, timeout, http, api, response
  http_status INTEGER
);

CREATE TABLE accounts (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,  -- 한 번 쓴 ID를 다시 쓰지 않는다(지운 계정의 주소가 다른 계정을 열지 않게)
  label              TEXT NOT NULL,
  network            TEXT NOT NULL,   -- meta.network와 같다
  script_type        TEXT NOT NULL CHECK (script_type IN ('native_segwit', 'nested_segwit', 'legacy')),
  xpub               TEXT NOT NULL,   -- 정규화한 xpub(메인넷) 또는 tpub(테스트 네트워크)
  master_fingerprint TEXT NOT NULL,   -- 소문자 16진수 8자
  account_path       TEXT NOT NULL,   -- 'h' 표기, 앞의 m/ 없음. 예: '84h/1h/0h'
  desc_external      TEXT NOT NULL,   -- getdescriptorinfo가 돌려준 descriptor(체크섬 포함)
  desc_internal      TEXT NOT NULL,
  deleting           INTEGER NOT NULL DEFAULT 0 CHECK (deleting IN (0, 1)),
  created_at         TEXT NOT NULL,
  updated_at         TEXT NOT NULL,
  UNIQUE (network, xpub, script_type)
);

CREATE TABLE addresses (
  account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  branch     INTEGER NOT NULL CHECK (branch IN (0, 1)),
  idx        INTEGER NOT NULL CHECK (idx >= 0),
  address    TEXT NOT NULL,
  used       INTEGER NOT NULL DEFAULT 0 CHECK (used IN (0, 1)),
  created_at TEXT NOT NULL,
  PRIMARY KEY (account_id, branch, idx),
  UNIQUE (account_id, address)
);

-- 계정 주소로 들어온 출력. 쓴 뒤에도 지우지 않는다. 쓴 여부는 spends로 판단한다.
CREATE TABLE utxos (
  account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  txid         TEXT NOT NULL,
  vout         INTEGER NOT NULL CHECK (vout >= 0),
  value_sats   INTEGER NOT NULL CHECK (value_sats >= 0),
  address      TEXT NOT NULL,
  branch       INTEGER NOT NULL CHECK (branch IN (0, 1)),
  idx          INTEGER NOT NULL CHECK (idx >= 0),
  block_height INTEGER,          -- NULL이면 멤풀
  block_hash   TEXT,
  PRIMARY KEY (account_id, txid, vout)
);
CREATE INDEX idx_utxos_address ON utxos(account_id, address);
CREATE INDEX idx_utxos_height  ON utxos(account_id, block_height);

-- 계정 출력을 쓴 기록(지출). 쓰인 출력 하나에 한 행.
CREATE TABLE spends (
  account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  prev_txid    TEXT NOT NULL,
  prev_vout    INTEGER NOT NULL,
  spend_txid   TEXT NOT NULL,
  spend_vin    INTEGER NOT NULL,
  value_sats   INTEGER NOT NULL, -- 쓰인 출력의 금액
  address      TEXT NOT NULL,    -- 쓰인 출력의 주소
  block_height INTEGER,          -- NULL이면 멤풀
  block_hash   TEXT,
  PRIMARY KEY (account_id, prev_txid, prev_vout)
);
CREATE INDEX idx_spends_spend  ON spends(account_id, spend_txid);
CREATE INDEX idx_spends_height ON spends(account_id, block_height);

-- 계정 기준으로 거래를 묶은 결과. utxos와 spends에서 다시 계산한다.
CREATE TABLE transactions (
  account_id    INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  txid          TEXT NOT NULL,
  block_height  INTEGER,         -- NULL이면 미확인
  block_hash    TEXT,
  block_time    INTEGER,         -- 블록 머리의 time(유닉스 초)
  received_sats INTEGER NOT NULL,
  sent_sats     INTEGER NOT NULL,
  net_sats      INTEGER NOT NULL, -- received_sats - sent_sats
  fee_sats      INTEGER,         -- 거래 전체의 수수료. 모르면 NULL
  fee_attempts  INTEGER NOT NULL DEFAULT 0,
  first_seen_at TEXT NOT NULL,
  PRIMARY KEY (account_id, txid)
);
CREATE INDEX idx_tx_height ON transactions(account_id, block_height);

CREATE TABLE sync_state (
  account_id       INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  cursor_height    INTEGER NOT NULL DEFAULT -1,  -- 체크포인트. 이 높이까지 반영했다
  cursor_hash      TEXT,
  keep_end_0       INTEGER NOT NULL DEFAULT 9,   -- 입금 주소 보관 범위의 끝 번호
  keep_end_1       INTEGER NOT NULL DEFAULT 9,   -- 잔돈 주소 보관 범위의 끝 번호
  window_end_0     INTEGER NOT NULL DEFAULT 999, -- 탐색 창의 끝 번호
  window_end_1     INTEGER NOT NULL DEFAULT 999,
  bf_from_0        INTEGER,      -- 진행 중인 되짚기(6.5.5절)의 입금 주소 번호 범위
  bf_to_0          INTEGER,
  bf_from_1        INTEGER,      -- 같은 되짚기의 잔돈 주소 번호 범위
  bf_to_1          INTEGER,
  bf_cursor_height INTEGER,      -- 되짚기가 반영한 높이
  bf_target_height INTEGER,      -- 되짚기가 훑을 마지막 높이
  pending_keep_0   INTEGER,      -- 주소 검색이 요청한 보관 범위 끝(6.5.10절). 다음 실행이 반영하고 비운다
  pending_keep_1   INTEGER,
  first_synced_at  TEXT,         -- 첫 동기화를 마친 시각. NULL이면 첫 동기화 전
  last_synced_at   TEXT,
  last_error       TEXT,
  updated_at       TEXT NOT NULL
);

CREATE TABLE sync_anchors (
  account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  height     INTEGER NOT NULL,
  block_hash TEXT NOT NULL,
  PRIMARY KEY (account_id, height)
);

CREATE TABLE sync_runs (
  id                INTEGER PRIMARY KEY,
  account_id        INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  trigger           TEXT NOT NULL CHECK (trigger IN ('register', 'manual', 'auto', 'startup', 'broadcast', 'search')),
  started_at        TEXT NOT NULL,
  finished_at       TEXT,
  result            TEXT CHECK (result IN ('ok', 'cancelled', 'error', 'interrupted')),
  start_height      INTEGER NOT NULL, -- 이 실행이 처음 훑은 높이(시작할 때의 cursor_height + 1)
  end_height        INTEGER,          -- 마칠 때의 cursor_height
  resumed           INTEGER NOT NULL DEFAULT 0, -- 첫 동기화를 체크포인트에서 이어받았으면 1
  reorg_rollback_to INTEGER,          -- 재조직으로 되돌린 높이. 없으면 NULL
  passes            TEXT NOT NULL DEFAULT '[]', -- JSON 배열(6.5.9절)
  error             TEXT
);
CREATE INDEX idx_sync_runs_account ON sync_runs(account_id, id);

CREATE TABLE drafts (
  id              INTEGER PRIMARY KEY,
  account_id      INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  kind            TEXT NOT NULL CHECK (kind IN ('send', 'split', 'merge')),
  status          TEXT NOT NULL CHECK (status IN ('draft', 'signed', 'broadcast')),
  fee_rate_x10    INTEGER NOT NULL, -- sat/vB의 10배. 2.5 sat/vB면 25
  vsize_estimate  INTEGER NOT NULL,
  fee_sats        INTEGER NOT NULL,
  unsigned_psbt   TEXT,             -- base64. 새 초안은 늘 채운다(서명 전 PSBT가 없는 옛 초안은 NULL)
  single_qr       INTEGER NOT NULL CHECK (single_qr IN (0, 1)),
  signed_tx_hex   TEXT,
  txid            TEXT,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  broadcast_at    TEXT
);
CREATE INDEX idx_drafts_account ON drafts(account_id, id);

CREATE TABLE draft_inputs (
  draft_id   INTEGER NOT NULL REFERENCES drafts(id) ON DELETE CASCADE,
  account_id INTEGER NOT NULL,
  txid       TEXT NOT NULL,
  vout       INTEGER NOT NULL,
  value_sats INTEGER NOT NULL,
  branch     INTEGER NOT NULL,
  idx        INTEGER NOT NULL,
  active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)), -- 전파하면 0
  PRIMARY KEY (draft_id, txid, vout)
);
CREATE UNIQUE INDEX idx_draft_inputs_lock ON draft_inputs(account_id, txid, vout) WHERE active = 1;

CREATE TABLE draft_outputs (
  draft_id   INTEGER NOT NULL REFERENCES drafts(id) ON DELETE CASCADE,
  n          INTEGER NOT NULL,   -- PSBT 안의 출력 번호
  address    TEXT NOT NULL,
  value_sats INTEGER NOT NULL,
  role       TEXT NOT NULL CHECK (role IN ('recipient', 'change', 'own')), -- own은 나누기와 합치기의 내 주소 출력
  branch     INTEGER,            -- 내 주소면 0 또는 1
  idx        INTEGER,
  PRIMARY KEY (draft_id, n)
);
