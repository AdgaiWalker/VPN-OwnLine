package main

import "testing"

func TestRunSelfCheck(t *testing.T) {
	res, err := runSelfCheck()
	if err != nil {
		t.Fatalf("runSelfCheck failed: %v", err)
	}
	if res["ok"] != true || res["version"] != Version || res["binary"] != "ownlined" || res["self_check"] != "ok" {
		t.Fatalf("unexpected self-check payload: %+v", res)
	}
}
