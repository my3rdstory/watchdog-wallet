package main

import "testing"

func TestParseFormatBTC(t *testing.T) {
	ok := map[string]int64{
		"1.00000000": 100000000, "-0.00000141": -141, "0.1": 10000000, "20": 2000000000,
		"0.00000001": 1, "0": 0, "-0.00000000": 0, "50.00000000": 5000000000,
	}
	for s, want := range ok {
		got, err := parseBTC(s)
		if err != nil || got != want {
			t.Errorf("%s: %d %v, %d를 기대함", s, got, err, want)
		}
	}
	for _, s := range []string{"", "-", "1e-8", "1E8", "0.123456789", ".5", "1.", "+1", "a", "1.2.3"} {
		if _, err := parseBTC(s); err == nil {
			t.Errorf("%q를 거부하지 않았다", s)
		}
	}
	for sats, want := range map[int64]string{141: "0.00000141", -141: "-0.00000141", 100000000: "1.00000000", 0: "0.00000000"} {
		if got := formatBTC(sats); got != want {
			t.Errorf("formatBTC(%d)=%s, %s를 기대함", sats, got, want)
		}
	}
}

func TestGuardPrivate(t *testing.T) {
	bad := [][]string{{"dumpwallet", "x"}, {"dumpprivkey", "a"}, {"backupwallet", "p"},
		{"-rpcwallet=a", "listdescriptors", "true"}, {"listdescriptors", "private=true"}}
	for _, a := range bad {
		if guardPrivate(a) == nil {
			t.Errorf("%v를 막지 않았다", a)
		}
	}
	if guardPrivate([]string{"-rpcwallet=signer", "listdescriptors"}) != nil {
		t.Error("인자 없는 listdescriptors를 막았다")
	}
}
