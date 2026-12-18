// Package psbtcheck는 서명 전 PSBT를 decodepsbt 결과와 초안으로 대조한다(PRD 6.7.4절 4~5단계).
// 순수 함수만 둔다. RPC를 부르지 않고, 오류 문구에 주소, 거래 ID, 금액, PSBT를 넣지 않는다.
package psbtcheck

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"watchdog-wallet/internal/corerpc"
)

// ErrMismatch는 대조에서 어긋난 모든 경우의 뿌리 오류다. 호출자는 errors.Is로 알아보고
// 화면에는 «서명 전 PSBT에 키 출처를 넣지 못했다»를 보인다.
var ErrMismatch = errors.New("서명 전 PSBT가 초안과 맞지 않는다")

// Input은 초안의 입력 하나다. Address는 그 UTXO의 주소다.
type Input struct {
	TxID    string
	Vout    int64
	Sats    int64
	Address string
	Branch  int
	Idx     int
}

// Output은 초안의 출력 하나다. Role은 recipient, change, own 가운데 하나다.
// Branch와 Idx는 role이 change나 own일 때만 쓴다.
type Output struct {
	N       int64
	Address string // 코어가 정규화한 주소(대문자 bech32는 소문자)
	SPKHex  string // 받는 출력(recipient)의 scriptPubKey 16진수. validateaddress가 돌려준 값
	Sats    int64
	Role    string
	Branch  int
	Idx     int
}

// Expect는 대조할 기대값이다.
type Expect struct {
	Fingerprint string // 마스터 지문 8자리 16진수. 대소문자 무시
	AccountPath string // 저장 꼴 "84h/1h/0h". "84'/1'/0'"도 같게 본다
	Nested      bool   // 네스티드 세그윗이면 true
	Inputs      []Input
	Outputs     []Output
	FeeSats     int64
}

func fail(kind string, idx int) error {
	if idx >= 0 {
		return fmt.Errorf("%w: %s(%d번)", ErrMismatch, kind, idx)
	}
	return fmt.Errorf("%w: %s", ErrMismatch, kind)
}

// normPath는 앞의 "m/"를 떼고 ' 와 H를 h로 바꾼다.
func normPath(p string) string {
	p = strings.TrimPrefix(p, "m/")
	p = strings.ReplaceAll(p, "'", "h")
	return strings.ReplaceAll(p, "H", "h")
}

func hasDeriv(ds []corerpc.PSBTDeriv, fp, accountPath string, branch, idx int) bool {
	if len(ds) == 0 {
		return false
	}
	want := normPath(accountPath) + "/" + strconv.Itoa(branch) + "/" + strconv.Itoa(idx)
	for _, d := range ds {
		if !strings.EqualFold(d.MasterFingerprint, fp) || normPath(d.Path) != want {
			return false
		}
	}
	return true
}

// VerifyUnsignedPSBT는 PRD 6.7.4절 5단계를 모두 검사한다. 입력 scriptPubKey는
// 저장소에 scriptPubKey 16진수가 없어 decodepsbt가 돌려주는 witness_utxo.scriptPubKey.address를
// UTXO 주소와 견주어 확인한다.
func VerifyUnsignedPSBT(dec *corerpc.DecodedPSBT, exp Expect) error {
	if dec == nil {
		return fail("해석 결과 없음", -1)
	}
	// 와치독 월렛은 PSBT 버전 0만 읽는다. 최상위 tx가 없거나 psbt_version이 0이 아니면 다른 검사보다 먼저 실패한다.
	if !dec.HasTx || dec.PSBTVersion != 0 {
		return fail("PSBT 버전 0이 아니다", -1)
	}
	if len(dec.Inputs) != len(exp.Inputs) || len(dec.Vin) != len(exp.Inputs) {
		return fail("입력 수", -1)
	}
	for i, in := range exp.Inputs {
		v := dec.Vin[i]
		if v.TxID != in.TxID || v.Vout != in.Vout {
			return fail("입력 순서", i)
		}
		d := dec.Inputs[i]
		if !d.HasWitnessUTXO {
			return fail("witness_utxo 없음", i)
		}
		if d.HasNonWitnessUTXO && !prevTxMatches(d, in) {
			return fail("non_witness_utxo", i)
		}
		if d.WitnessSats != in.Sats {
			return fail("witness_utxo 금액", i)
		}
		if in.Address == "" || d.WitnessScript.Address != in.Address {
			return fail("witness_utxo scriptPubKey", i)
		}
		if !hasDeriv(d.Derivs, exp.Fingerprint, exp.AccountPath, in.Branch, in.Idx) {
			return fail("입력 키 출처", i)
		}
		if exp.Nested && (!d.HasRedeemScript || d.RedeemScriptHex == "") {
			return fail("입력 redeem_script", i)
		}
	}
	if len(dec.Vout) != len(exp.Outputs) || len(dec.Outputs) != len(exp.Outputs) {
		return fail("출력 수", -1)
	}
	for i, o := range exp.Outputs {
		v := dec.Vout[i]
		if v.N != o.N || v.N != int64(i) {
			return fail("출력 순서", i)
		}
		if v.Address != o.Address || v.Sats != o.Sats {
			return fail("출력 주소나 금액", i)
		}
		if o.Role == "recipient" && (o.SPKHex == "" || !strings.EqualFold(v.SPKHex, o.SPKHex)) {
			return fail("출력 scriptPubKey", i)
		}
		if o.Role == "change" || o.Role == "own" {
			d := dec.Outputs[i]
			if !hasDeriv(d.Derivs, exp.Fingerprint, exp.AccountPath, o.Branch, o.Idx) {
				return fail("출력 키 출처", i)
			}
			if o.Role == "change" && exp.Nested && (!d.HasRedeemScript || d.RedeemScriptHex == "") {
				return fail("출력 redeem_script", i)
			}
		}
	}
	if !dec.HasFee || dec.FeeSats != exp.FeeSats {
		return fail("수수료", -1)
	}
	return nil
}

// Ref는 주소 체인(0 외부, 1 잔돈)과 번호다.
type Ref struct {
	Branch int
	Idx    int
}

// ScanRanges는 utxoupdatepsbt의 범위 끝 R0, R1을 돌려준다.
// R_b = max(window_end_b, 이 초안이 쓰는 그 주소 체인의 가장 큰 번호)(PRD 6.7.4절 4단계).
// refs에는 입력과 내 주소로 가는 출력(change, own)의 주소 체인/번호를 모두 넣는다.
func ScanRanges(windowEnd0, windowEnd1 int, refs []Ref) (r0, r1 int) {
	r0, r1 = windowEnd0, windowEnd1
	for _, r := range refs {
		switch r.Branch {
		case 0:
			r0 = max(r0, r.Idx)
		case 1:
			r1 = max(r1, r.Idx)
		}
	}
	return r0, r1
}

// prevTxMatches는 non_witness_utxo(앞 거래 전체)가 이 입력의 거래이고, 그 출력이 witness_utxo와 같은 금액과
// scriptPubKey인지 본다. 코어는 앞 거래를 찾을 수 있으면(멤풀의 미확인 앞 거래 등) 이 항목을 함께 넣는다.
// 하드월렛 가운데에는 세그윗 입력에도 앞 거래 전체를 바라는 것이 있어 지우지 않고 맞는지만 확인한다.
func prevTxMatches(d corerpc.DecodedPSBTInput, in Input) bool {
	t := d.NonWitnessTx
	if t == nil || t.TxID != in.TxID {
		return false
	}
	for _, o := range t.Vout {
		if o.N == in.Vout {
			return o.Sats == in.Sats && o.Sats == d.WitnessSats && o.SPKHex != "" &&
				strings.EqualFold(o.SPKHex, d.WitnessScript.Hex) && o.Address == in.Address
		}
	}
	return false
}
