package localsetup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactDiagDetailCoversAllNineSampleClasses(t *testing.T) {
	input := map[string]any{
		"akid":              "tencent err AKIDCANARY0123456789",
		"vless":             "link vless://vless-canary-uuid@203.0.113.10:443?security=reality",
		"hysteria2":         "link hysteria2://hy2-canary-pass@203.0.113.11:443?insecure=1",
		"socks5":            "upstream socks5://u:socks-canary-pass@203.0.113.12:1080",
		"userpass_hostport": "dial user1:up-canary-pass@203.0.113.13:8080",
		"hostport_userpass": "proxy 203.0.113.14:6174:ispuser:hp-canary-pass",
		"pem":               "key -----BEGIN PRIVATE KEY-----\npem-canary-body\n-----END PRIVATE KEY-----",
		"sub_path":          "fetch https://panel.example/s/sub-canary-token123",
		"join_path":         "fetch https://panel.example/join/join-canary-token123",
		"curl_cmd":          "curl -fsSL https://panel.example/join/curl-canary-tok | bash",
		"handle":            "ref vh_handleCanary chk_checkCanary",
		"auth_type":         "password",
		"credential_type":   "ssh_key",
		"token_ttl":         3600,
		"password":          "direct-key-canary",
	}

	got := RedactDiagDetail(input)
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(raw)

	forbidden := []string{
		"AKIDCANARY0123456789",
		"vless-canary-uuid",
		"hy2-canary-pass",
		"socks-canary-pass",
		"up-canary-pass",
		"hp-canary-pass",
		"pem-canary-body",
		"sub-canary-token123",
		"join-canary-token123",
		"curl-canary-tok",
		"vh_handleCanary",
		"chk_checkCanary",
		"direct-key-canary",
	}
	for _, needle := range forbidden {
		if strings.Contains(encoded, needle) {
			t.Fatalf("RedactDiagDetail leaked %q: %s", needle, encoded)
		}
	}

	if got["auth_type"] != "password" || got["credential_type"] != "ssh_key" || got["token_ttl"] != 3600 {
		t.Fatalf("safeMetaKeys were falsely masked: %+v", got)
	}
	if got["password"] != "[REDACTED]" {
		t.Fatalf("expected secret key password to be [REDACTED], got %v", got["password"])
	}

	// Regression checks for semicolon passwords, short Bearer, full URLs, and api_key.
	extra := RedactDiagDetail(map[string]any{
		"semi1":                    "password=;FAKE_CANARY",
		"semi2":                    "password=alpha;FAKE_CANARY",
		"quoted":                   "password='Alpha1234'FAKE_CANARY",
		"quoted_semi":              "password='Alpha1234';FAKE_CANARY",
		"quoted_comma":             "password='Alpha1234',FAKE_CANARY",
		"dquoted_semi":             `password="Alpha1234";FAKE_CANARY`,
		"dquoted_key_eq":           `"password"=FAKE_CANARY`,
		"squoted_dict":             `{'password': 'FAKE_CANARY'}`,
		"json_str":                 `{"password":"JSON_SECRET_CANARY","ok":true}`,
		"json_arr":                 `{"password":["FAKE_ARR_1","FAKE_ARR_2"],"ok":true}`,
		"json_nested":              `{"password":{"inner":"FAKE_NESTED"},"ok":true}`,
		"json_escaped":             `{\"password\":\"FAKE_ESC\",\"ok\":true}`,
		"emb_esc_arr":              `resp={\"password\":[\"FAKE_EA1\",\"FAKE_EA2\"],\"ok\":true} end`,
		"emb_esc_quote":            `resp={\"password\":\"a\\\"bFAKE_EQ\",\"ok\":true} end`,
		"emb_kv":                   `resp={"msg":"password=FAKE_EKV","ok":true} end`,
		"handle_key_str":           `{"handles":{"vh_FAKE_HK_STR":true}}`,
		"handle_key_map":           map[string]any{"vh_FAKE_HK_MAP": true},
		"big_int_json":             `{"id":9007199254740993,"password":"FAKE_BIGINT_PW"}`,
		"meta":                     map[string]any{"log": `resp={\"password\":[\"FAKE_ML_1\",\"FAKE_ML_2\"],\"ok\":true} end`},
		"esc_arr_kv":               `resp=[\"password=FAKE_ARR_KV\",\"keep\"] end`,
		"kv_json_val":              `password={"value":"FAKE_KV_JSON"} end`,
		"kv_bracket_plain":         `password=alpha[123]FAKE_BRKT_1 end`,
		"kv_bracket_squote":        `password='alpha [123]FAKE_BRKT_2' end`,
		"kv_bracket_dquote":        `password="alpha [123]FAKE_BRKT_3" end`,
		"kv_quoted_space_suffix":   `password='alpha beta'[123]FAKE_BRKT_4 end`,
		"kv_chained_array":         `password=alpha;token=["FAKE_CH_1", "FAKE_CH_2"] end`,
		"kv_chained_spaced_array":  `password=alpha;token= ["FAKE_CHS_1", "FAKE_CHS_2"] end`,
		"kv_quoted_colon_dquote":   `resp="password": ["FAKE_QC_1", "FAKE_QC_2"] end`,
		"kv_quoted_colon_squote":   `resp='password': ["FAKE_QCS_1", "FAKE_QCS_2"] end`,
		"kv_quoted_colon_esc":      `resp=\"password\": [\"FAKE_QCE_1\", \"FAKE_QCE_2\"] end`,
		"kv_handle_prefix":         `vh_FAKE_HP_password=[123] end`,
		"kv_apostrophe":            `password=don't [1] status='ready' retries=3`,
		"kv_formfeed":              "password=don't\f[1] status='ready'",
		"kv_vtab_after":            "password=don't\v[1] status='ready'",
		"kv_vtab_before":           "password=\v[\"FAKE_VT_1\",\"FAKE_VT_2\"] end",
		"kv_mixed_dquote":          `password=alpha"FAKE_MQD_1 FAKE_MQD_2"[123] end`,
		"kv_mixed_squote":          `password=alpha'FAKE_MQS_1 FAKE_MQS_2'[123] end`,
		"kv_quoted_colon_comma":    `resp="password":"FAKE_QCC","status":"ready" retries=3 context=[1]`,
		"kv_multiline_dquote":      "password=\"FAKE_MLD_1\nFAKE_MLD_2\"[123] end",
		"kv_multiline_squote":      "password='FAKE_MLS_1\nFAKE_MLS_2'[123] end",
		"kv_multiline_esc":         "password=\\\"FAKE_MLE_1\nFAKE_MLE_2\\\"[123] end",
		"kv_unclosed_dquote":       `password="FAKE_UCD_1 FAKE_UCD_2`,
		"kv_qcolon_chain_array":    `resp="password":alpha;token= ["FAKE_QCA_1", "FAKE_QCA_2"] end`,
		"kv_qcolon_unquoted_comma": `resp="password":FAKE_QUC_1,FAKE_QUC_2 context=[1]`,
		"kv_mixed_nobracket":       `password=alpha"FAKE_MNB_1 FAKE_MNB_2" end`,
		"kv_mixed_eq_close":        `password=alpha"FAKE_MEQ_1 FAKE_MEQ_2="[123] end`,
		"kv_preserve_esc_status":   `password=alpha\" status=\"ready\" retries=3 context=[1]`,
		"kv_preserve_eq_status":    `password=alpha" status = "ready" retries=3 context=[1]`,
		"bearer_kv_like":           `Authorization: Bearer FAKE_BEARER_password==`,
		"bearer_kv_like_ctx":       `Authorization: Bearer FAKE_BEARER_password== context=[1]`,
		"kv_mixed_sibling_note":    `password=alpha"FAKE_MNS_1 FAKE_MNS_2"[123] note='5"'`,
		"kv_apostrophe_sibling":    `password=don't status="it's ready"`,
		"kv_apostrophe_esc_sib":    `password=don't status=\"it's ready\"`,
		"kv_qcolon_arr_sibling":    `resp="password":[1,2],"status":"ready" retries=3 context=[1]`,
		"password_vh_FAKE_DIAGKEY": "FAKE_DIAGVAL",
		"bearer":                   "Authorization: Bearer x",
		"api_key":                  "RAW_API_KEY_CANARY",
		"sub-token":                "RAW_SUB_TOKEN_CANARY",
		"sub":                      "https://panel.invalid/s/tok",
		"join":                     "https://panel.invalid/join/tok123",
		"keep":                     "https://panel.invalid/join/agent/heartbeat",
	})
	extraRaw, _ := json.Marshal(extra)
	for _, needle := range []string{"FAKE_CANARY", "JSON_SECRET_CANARY", "FAKE_ARR_1", "FAKE_ARR_2", "FAKE_NESTED", "FAKE_ESC", "FAKE_EA1", "FAKE_EA2", "FAKE_EQ", "FAKE_EKV", "FAKE_HK_STR", "FAKE_HK_MAP", "FAKE_BIGINT_PW", "FAKE_ML_1", "FAKE_ML_2", "FAKE_ARR_KV", "FAKE_KV_JSON", "FAKE_BRKT_1", "FAKE_BRKT_2", "FAKE_BRKT_3", "FAKE_BRKT_4", "FAKE_CH_1", "FAKE_CH_2", "FAKE_CHS_1", "FAKE_CHS_2", "FAKE_QC_1", "FAKE_QC_2", "FAKE_QCS_1", "FAKE_QCS_2", "FAKE_QCE_1", "FAKE_QCE_2", "FAKE_VT_1", "FAKE_VT_2", "FAKE_MQD_1", "FAKE_MQD_2", "FAKE_MQS_1", "FAKE_MQS_2", "FAKE_QCC", "FAKE_MLD_1", "FAKE_MLD_2", "FAKE_MLS_1", "FAKE_MLS_2", "FAKE_MLE_1", "FAKE_MLE_2", "FAKE_UCD_1", "FAKE_UCD_2", "FAKE_QCA_1", "FAKE_QCA_2", "FAKE_QUC_1", "FAKE_QUC_2", "FAKE_MNB_1", "FAKE_MNB_2", "FAKE_MEQ_1", "FAKE_MEQ_2", "FAKE_BEARER_password", "FAKE_MNS_1", "FAKE_MNS_2", "FAKE_HP", "FAKE_DIAGKEY", "FAKE_DIAGVAL", "Bearer x", "RAW_API_KEY_CANARY", "RAW_SUB_TOKEN_CANARY", "/s/tok", "tok123"} {
		if strings.Contains(string(extraRaw), needle) {
			t.Fatalf("RedactDiagDetail leaked %q: %s", needle, string(extraRaw))
		}
	}
	for _, k := range []string{"kv_json_val", "kv_bracket_plain", "kv_bracket_squote", "kv_bracket_dquote", "kv_quoted_space_suffix", "kv_chained_array", "kv_chained_spaced_array", "kv_mixed_dquote", "kv_mixed_squote", "kv_multiline_dquote", "kv_multiline_squote", "kv_multiline_esc", "kv_mixed_nobracket", "kv_mixed_eq_close"} {
		if extra[k] != "password=[REDACTED] end" {
			t.Fatalf("expected %s redacted cleanly, got %q", k, extra[k])
		}
	}
	if extra["kv_handle_prefix"] != "[REDACTED]=[REDACTED] end" {
		t.Fatalf("expected handle prefix redacted cleanly, got %q", extra["kv_handle_prefix"])
	}
	if extra["kv_apostrophe"] != "password=[REDACTED] [1] status='ready' retries=3" {
		t.Fatalf("expected apostrophe value redacted preserving fields, got %q", extra["kv_apostrophe"])
	}
	if extra["kv_formfeed"] != "password=[REDACTED]\f[1] status='ready'" {
		t.Fatalf("expected formfeed value redacted preserving fields, got %q", extra["kv_formfeed"])
	}
	if extra["kv_vtab_after"] != "password=[REDACTED]\v[1] status='ready'" {
		t.Fatalf("expected vtab-after value redacted preserving fields, got %q", extra["kv_vtab_after"])
	}
	if extra["kv_vtab_before"] != "password=\v[REDACTED] end" {
		t.Fatalf("expected vtab-before array redacted cleanly, got %q", extra["kv_vtab_before"])
	}
	if extra["kv_quoted_colon_comma"] != `resp="password":"[REDACTED]","status":"ready" retries=3 context=[1]` {
		t.Fatalf("expected quoted-colon comma sibling fields preserved, got %q", extra["kv_quoted_colon_comma"])
	}
	if extra["kv_unclosed_dquote"] != `password=[REDACTED]` {
		t.Fatalf("expected unclosed opening quote redacted fail-closed, got %q", extra["kv_unclosed_dquote"])
	}
	if extra["kv_qcolon_chain_array"] != `resp="password":[REDACTED] end` {
		t.Fatalf("expected quoted-colon chained array redacted cleanly, got %q", extra["kv_qcolon_chain_array"])
	}
	if extra["kv_qcolon_unquoted_comma"] != `resp="password":[REDACTED] context=[1]` {
		t.Fatalf("expected quoted-colon unquoted comma redacted cleanly, got %q", extra["kv_qcolon_unquoted_comma"])
	}
	if extra["kv_preserve_esc_status"] != `password=[REDACTED] status=\"ready\" retries=3 context=[1]` {
		t.Fatalf("expected escaped status field preserved, got %q", extra["kv_preserve_esc_status"])
	}
	if extra["kv_preserve_eq_status"] != `password=[REDACTED] status = "ready" retries=3 context=[1]` {
		t.Fatalf("expected spaced-eq status field preserved, got %q", extra["kv_preserve_eq_status"])
	}
	if extra["bearer_kv_like"] != `Authorization: Bearer [REDACTED]` {
		t.Fatalf("expected bearer token with password= redacted fully, got %q", extra["bearer_kv_like"])
	}
	if extra["bearer_kv_like_ctx"] != `Authorization: Bearer [REDACTED] context=[1]` {
		t.Fatalf("expected bearer token with password= and context redacted cleanly, got %q", extra["bearer_kv_like_ctx"])
	}
	if extra["kv_mixed_sibling_note"] != `password=[REDACTED] note='5"'` {
		t.Fatalf("expected mixed quote password redacted preserving note, got %q", extra["kv_mixed_sibling_note"])
	}
	if extra["kv_apostrophe_sibling"] != `password=[REDACTED] status="it's ready"` {
		t.Fatalf("expected apostrophe password redacted preserving status, got %q", extra["kv_apostrophe_sibling"])
	}
	if extra["kv_apostrophe_esc_sib"] != `password=[REDACTED] status=\"it's ready\"` {
		t.Fatalf("expected apostrophe password redacted preserving escaped status, got %q", extra["kv_apostrophe_esc_sib"])
	}
	if extra["kv_qcolon_arr_sibling"] != `resp="password":[REDACTED],"status":"ready" retries=3 context=[1]` {
		t.Fatalf("expected quoted-colon array sibling fields preserved, got %q", extra["kv_qcolon_arr_sibling"])
	}
	colInput := map[string]any{"[REDACTED]": "keep_lit", "vh_COLLIDE_A": 1, "vh_COLLIDE_B": 2}
	firstCol, _ := json.Marshal(RedactDiagDetail(colInput))
	for i := 0; i < 20; i++ {
		got, _ := json.Marshal(RedactDiagDetail(colInput))
		if string(got) != string(firstCol) {
			t.Fatalf("non-deterministic diag collision output on iter %d: %s != %s", i, got, firstCol)
		}
	}
	var colObj map[string]any
	_ = json.Unmarshal(firstCol, &colObj)
	if colObj["[REDACTED]"] != "keep_lit" || colObj["[REDACTED]_1"] != float64(1) || colObj["[REDACTED]_2"] != float64(2) {
		t.Fatalf("unexpected diag collision object: %+v", colObj)
	}
	if !strings.Contains(extra["big_int_json"].(string), "9007199254740993") {
		t.Fatalf("64-bit integer precision lost in diag detail: %q", extra["big_int_json"])
	}
	for _, k := range []string{"json_str", "json_arr", "json_nested"} {
		var parsedJSON map[string]any
		if err := json.Unmarshal([]byte(extra[k].(string)), &parsedJSON); err != nil || parsedJSON["ok"] != true || parsedJSON["password"] != "[REDACTED]" {
			t.Fatalf("expected valid redacted JSON string for %s preserving ok=true, got %q err=%v", k, extra[k], err)
		}
	}
	for _, k := range []string{"emb_esc_arr", "emb_esc_quote"} {
		val := extra[k].(string)
		innerEsc := val[len("resp=") : len(val)-len(" end")]
		var unesc2 string
		if err := json.Unmarshal([]byte(`"`+innerEsc+`"`), &unesc2); err != nil {
			t.Fatalf("expected valid embedded escaped JSON for %s, got %q err=%v", k, val, err)
		}
		var parsed2 map[string]any
		if err := json.Unmarshal([]byte(unesc2), &parsed2); err != nil || parsed2["ok"] != true || parsed2["password"] != "[REDACTED]" {
			t.Fatalf("expected valid inner embedded escaped JSON for %s, got %q err=%v", k, unesc2, err)
		}
	}
	embKV := extra["emb_kv"].(string)
	var parsedEmbKV map[string]any
	if err := json.Unmarshal([]byte(embKV[len("resp="):len(embKV)-len(" end")]), &parsedEmbKV); err != nil || parsedEmbKV["ok"] != true {
		t.Fatalf("expected valid embedded JSON preserving ok=true, got %q err=%v", embKV, err)
	}
	var unesc string
	if err := json.Unmarshal([]byte(`"`+extra["json_escaped"].(string)+`"`), &unesc); err != nil {
		t.Fatalf("expected valid escaped JSON string, got %q err=%v", extra["json_escaped"], err)
	}
	var parsedEsc map[string]any
	if err := json.Unmarshal([]byte(unesc), &parsedEsc); err != nil || parsedEsc["ok"] != true || parsedEsc["password"] != "[REDACTED]" {
		t.Fatalf("expected valid inner escaped JSON preserving ok=true, got %q err=%v", unesc, err)
	}
	if extra["keep"] != "https://panel.invalid/join/agent/heartbeat" {
		t.Fatalf("heartbeat URL falsely redacted: %v", extra["keep"])
	}
}

func TestValidateUXEpisodeChecksSurfacePlatformAndTriggers(t *testing.T) {
	if _, err := ValidateUXEpisode(map[string]any{"episode": "setup_server", "outcome": "direct_hit", "surface": "bad_surface"}); err == nil {
		t.Fatal("expected invalid surface error")
	}
	if _, err := ValidateUXEpisode(map[string]any{"episode": "setup_server", "outcome": "direct_hit", "platform": "bad_platform"}); err == nil {
		t.Fatal("expected invalid platform error")
	}
	ep, err := ValidateUXEpisode(map[string]any{
		"episode":  "setup_server",
		"outcome":  "direct_hit",
		"surface":  "local_setup",
		"platform": "macos",
		"triggers": []any{"missing_host_guide", "unknown_trigger"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tr, _ := ep["triggers"].([]string)
	if len(tr) != 1 || tr[0] != "missing_host_guide" {
		t.Fatalf("expected valid trigger preserved, got %+v", ep["triggers"])
	}
}
