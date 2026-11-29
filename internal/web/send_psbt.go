package web

import (
	"context"

	"github.com/skip2/go-qrcode"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/psbtcheck"
	"watchdog-wallet/internal/store"
)

const msgPSBTMismatch = "서명 전 PSBT에 키 출처를 넣지 못했다"

// buildUnsignedPSBT는 PRD 6.7.4절 3~5단계다. 입력은 고른 UTXO 순서, 출력은 outs 순서 그대로
// createpsbt에 넘기고, utxoupdatepsbt로 witness_utxo와 키 출처를 채우고, decodepsbt 결과를 초안과 대조한다.
// RPC가 실패하면 그 오류를, 대조가 어긋나면 psbtcheck.ErrMismatch를 감싼 오류를 돌려준다.
// 받는 출력의 주소는 validateaddress가 정규화해 돌려준 값이고, recipientSPK는 그 scriptPubKey 16진수다.
// 오류와 로그에 PSBT, 주소, 거래 ID, 금액을 담지 않는다.
func buildUnsignedPSBT(ctx context.Context, cl *corerpc.Client, a store.Account, inputs []store.DraftInput,
	addrs map[store.Outpoint]string, outs []store.DraftOutput, recipientSPK string, feeSats int64) (string, error) {
	pin := make([]corerpc.PSBTInput, len(inputs))
	exIn := make([]psbtcheck.Input, len(inputs))
	var refs []psbtcheck.Ref
	for i, in := range inputs {
		pin[i] = corerpc.PSBTInput{TxID: in.TxID, Vout: in.Vout}
		exIn[i] = psbtcheck.Input{TxID: in.TxID, Vout: int64(in.Vout), Sats: in.ValueSats,
			Address: addrs[store.Outpoint{TxID: in.TxID, Vout: in.Vout}], Branch: in.Branch, Idx: in.Index}
		refs = append(refs, psbtcheck.Ref{Branch: in.Branch, Idx: in.Index})
	}
	pout := make([]corerpc.PSBTOutput, len(outs))
	exOut := make([]psbtcheck.Output, len(outs))
	for i, o := range outs {
		pout[i] = corerpc.PSBTOutput{Address: o.Address, Sats: o.ValueSats}
		exOut[i] = psbtcheck.Output{N: int64(o.N), Address: o.Address, Sats: o.ValueSats, Role: o.Role}
		if o.Role == store.RoleRecipient {
			exOut[i].SPKHex = recipientSPK
		}
		if o.Branch != nil && o.Index != nil {
			exOut[i].Branch, exOut[i].Idx = *o.Branch, *o.Index
			refs = append(refs, psbtcheck.Ref{Branch: *o.Branch, Idx: *o.Index})
		}
	}
	raw, err := cl.CreatePSBT(ctx, pin, pout)
	if err != nil {
		return "", err
	}
	r0, r1 := psbtcheck.ScanRanges(a.WindowEnd0, a.WindowEnd1, refs)
	updated, err := cl.UTXOUpdatePSBT(ctx, raw, a.DescExternal, r0, a.DescInternal, r1)
	if err != nil {
		return "", err
	}
	dec, err := cl.DecodePSBT(ctx, updated)
	if err != nil {
		return "", err
	}
	err = psbtcheck.VerifyUnsignedPSBT(dec, psbtcheck.Expect{Fingerprint: a.MasterFingerprint, AccountPath: a.AccountPath,
		Nested: a.ScriptType == account.NestedSegwit, Inputs: exIn, Outputs: exOut, FeeSats: feeSats})
	if err != nil {
		return "", err
	}
	return updated, nil
}

// fitsSingleQR는 base64 PSBT가 단일 QR(오류 정정 Medium)에 담기는지 본다(PRD 6.7.4절 6단계).
// 담지 못하거나 라이브러리가 패닉을 일으키면 거짓이다. 그림은 만들지 않는다.
func fitsSingleQR(psbt string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_, err := qrcode.New(psbt, qrcode.Medium)
	return err == nil
}
