> 담는 절: 5.5

### 5.5 JSON API

수용 테스트가 판정 근거로 쓰는 읽기 전용 API다. 화면과 같은 데이터를 돌려준다. 모두 GET이고 로그인이 필요하며 응답은 `application/json; charset=utf-8`이다. 금액은 sats 정수, 높이는 정수 또는 `null`, 시각은 UTC RFC 3339다. 목록은 쪽을 나누지 않고 전부 돌려준다.

참과 거짓의 형식은 필드마다 정해져 있고 한 API 안에서도 섞인다. 지금 값을 그대로 두며 바꾸지 않는다(수용 테스트가 이 형식으로 읽는다).

| 형식 | 필드 |
|---|---|
| 0 또는 1인 정수 | 실행 객체의 `resumed`(4.2절의 열 값 그대로) |
| JSON 불리언(`true`, `false`) | 계정 객체의 `sync.first_sync_done`, `can_send`, 주소의 `used`, 거래 객체의 `fee_paid_by_sender`, `internal_move`, `/api/sync/status`의 `accounts[].first_sync_done`, 초안 객체의 `single_qr`(DB는 0/1), `/api/status`의 `config.cookie_secure`, `node.configured`, `node.reachable`, `node.initial_block_download`, `node.pruned`, `node.blockfilterindex.present`, `node.blockfilterindex.synced`, `tor.enabled` |

- 새로 더하는 참과 거짓 필드는 JSON 불리언으로 낸다. `resumed`만 예외다. HTML 표지의 참과 거짓(`data-used`, `data-fee-paid-by-sender`, `data-single-qr`)은 글자 `true`, `false`다(5.6절).

| 경로 | 돌려주는 것 |
|---|---|
| `/api/status` | 앱과 노드 상태 |
| `/api/accounts` | `{"accounts": [계정 객체...]}` |
| `/api/accounts/{id}` | 계정 객체 |
| `/api/accounts/{id}/addresses?branch=0\|1` | `{"branch":0, "addresses":[{"index":0, "address":"…", "used":true}]}`. `branch`는 생략할 수 없고 `0`이나 `1`이 아니면(생략, 빈 값 포함) 400과 `{"error":"branch는 0 또는 1이다"}` |
| `/api/accounts/{id}/utxos` | `{"utxos":[UTXO 객체...]}` 아직 쓰지 않은 출력과 멤풀이 쓰는 중인 출력 |
| `/api/accounts/{id}/transactions` | `{"transactions":[거래 객체...]}` |
| `/api/sync/status` | 대기 줄과 진행 상황 |
| `/api/sync/runs?account={id}` | `{"runs":[실행 객체...]}` 새것부터. `account`를 생략하면 모든 계정이다. 값이 비거나 정수가 아니면 400과 `{"error":"account는 정수여야 한다"}`, 없는 계정이면 404 |
| `/api/fee-rate?account={id}` | 수수료율 제안(6.6.3절) |
| `/api/drafts/{id}` | 초안 객체 |
| `/api/accounts/{id}/drafts` | `{"drafts":[초안 객체...]}` 그 계정의 초안 전부(상태와 상관없이, 지운 초안은 없다), 새것부터. 초안이 없으면 빈 배열 |
| `/api/notify/log` | `{"log":[알림 기록...]}` 새것부터 20개(아래 «알림 기록») |

`/api/status`:

```json
{
  "network": "regtest",
  "app_version": "0.1.0",
  "schema_version": 1,
  "config": {"scan_batch_blocks": 10, "scan_batch_pause_ms": 200, "sync_interval_sec": 10, "cookie_secure": true},
  "node": {
    "configured": true, "reachable": true, "chain": "regtest",
    "blocks": 250, "headers": 250, "initial_block_download": false,
    "version": 320100, "subversion": "/Satoshi:32.1.0/", "pruned": false,
    "blockfilterindex": {"present": true, "synced": true, "best_block_height": 250},
    "warnings": [], "error": null
  },
  "tor": {"enabled": false, "onion_host": null}
}
```

계정 객체:

```json
{
  "id": 1, "label": "시험 네이티브", "script_type": "native_segwit",
  "xpub": "tpub…", "master_fingerprint": "d34db33f", "account_path": "84h/1h/0h",
  "descriptors": {"external": "wpkh([d34db33f/84h/1h/0h]tpub…/0/*)#…", "internal": "wpkh([d34db33f/84h/1h/0h]tpub…/1/*)#…"},
  "balance": {"confirmed_sats": 0, "unconfirmed_sats": 0, "total_sats": 0},
  "sync": {
    "state": "idle", "first_sync_done": true,
    "checkpoint_height": 250, "checkpoint_hash": "…",
    "keep_end": {"external": 1510, "internal": 12},
    "window_end": {"external": 2500, "internal": 1002},
    "last_used": {"external": 1500, "internal": 2},
    "last_synced_at": "…", "last_error": null
  },
  "can_send": true, "created_at": "…"
}
```

- `sync.state`: `queued`, `running`, `idle`, `error`, `cancelled`. `last_used`는 사용한 주소가 없으면 `null`.

UTXO 객체: `{"txid","vout","value_sats","address","branch","index","block_height","confirmations","spent_by_mempool_txid","locked_by_draft_id"}`. 뒤의 둘은 해당이 없으면 `null`.

거래 객체: `{"txid","block_height","block_hash","block_time","confirmations","received_sats","sent_sats","net_sats","fee_sats","fee_paid_by_sender","category","internal_move"}`. `category`는 `incoming` 또는 `outgoing`.

`/api/sync/status`:

```json
{
  "running": {"account_id": 1, "run_id": 7, "phase": "scan", "cursor_height": 120, "target_height": 300, "percent": 40.2,
              "backfill": null},
  "queue": [2, 3],
  "next_auto_sync_at": "…",
  "accounts": [{"id": 1, "state": "running", "checkpoint_height": 120, "first_sync_done": false, "last_error": null}]
}
```

- `running`은 도는 계정이 없으면 `null`. 일꾼이 계정을 대기 줄에서 꺼냈지만 실행 행(6.5.3절 1단계)을 아직 만들지 않은 동안(보통 몇 밀리초)에도 `running`은 `null`이고, 그 계정은 `queue`의 맨 앞에 있으며 상태는 `queued`다. 그래서 `running`이 `null`이 아니면 `run_id`와 `cursor_height`가 늘 함께 있다. `target_height`는 목표 높이를 아직 정하지 않았으면 `null`이다. `phase`는 `scan`(본 훑기), `backfill`(되짚기), `mempool`, `fees` 가운데 하나다. `backfill`은 되짚기 중이면 `{"from_height":0, "cursor_height":40, "target_height":120}`.
- `percent`는 본 훑기면 `(cursor_height + 1) / (target_height + 1) × 100`, 되짚기면 되짚기 구간 기준(`backfill`의 `(cursor_height + 1) / (target_height + 1) × 100`)으로 계산하고 소수 첫째 자리까지 쓴다. `mempool`, `fees` 단계도 본 훑기와 같은 식(바깥의 `cursor_height`, `target_height`)으로 계산하므로 본 훑기를 마친 뒤의 두 단계는 보통 100이다. 목표 높이를 모르면(`target_height`가 `null`) 0이고, 값은 0~100으로 자른다. 화면의 진행 문구는 6.5.9절.

실행 객체: `{"id","account_id","trigger","started_at","finished_at","result","start_height","end_height","resumed","reorg_rollback_to","passes","error"}`. `resumed`는 0 또는 1인 정수다(4.2절의 열 값 그대로. 불리언으로 내지 않는다. 위 형식 표). `passes`는 6.5.9절. `started_at`, `finished_at`은 4.1절의 나노초 시각이다.

초안 객체:

```json
{
  "id": 5, "account_id": 1, "kind": "send", "status": "draft",
  "fee_rate_sat_vb": 2.5, "vsize_estimate": 141, "fee_sats": 353,
  "inputs": [{"txid": "…", "vout": 0, "value_sats": 100000000, "branch": 0, "index": 0}],
  "outputs": [{"n": 0, "address": "…", "value_sats": 30000000, "role": "recipient", "branch": null, "index": null}],
  "unsigned_psbt": "cHNidP8B…", "single_qr": true,
  "bbqr": {"parts": ["B$2P0300…", "B$2P0301…", "B$2P0302…"], "frame_ms": 300},
  "txid": null, "broadcast_at": null
}
```

알림 기록: `{"id","created_at","kind","slot","attempts","result","error_kind","http_status"}`. 필드 이름은 4.2절 `notify_log`의 열 이름 그대로다. `created_at`은 UTC RFC 3339, `kind`는 `scheduled` 또는 `test`, `result`는 `sent`, `failed`, `cancelled` 가운데 하나다. `slot`, `error_kind`, `http_status`는 값이 없으면 `null`이다.
