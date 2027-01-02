package redact

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRedactTextCoversAllSecretClasses(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"akid", "err=AKIDABCDEF1234567890", "AKIDABCDEF1234567890"},
		{"vless", "uri=vless://uuid-canary-111@203.0.113.10:443?security=reality", "uuid-canary-111"},
		{"hysteria2", "uri=hysteria2://hy2passcanary@203.0.113.11:8443?insecure=1", "hy2passcanary"},
		{"socks5", "proxy=socks5://alice:sockscanary@203.0.113.12:1080", "sockscanary"},
		{"userpass_hostport", "dial usercanary:passcanary@203.0.113.13:8080 failed", "passcanary"},
		{"hostport_userpass", "isp=203.0.113.14:6174:ispuser:isppasscanary", "isppasscanary"},
		{"pem", "-----BEGIN OPENSSH PRIVATE KEY-----\npemsecretcanary\n-----END OPENSSH PRIVATE KEY-----", "pemsecretcanary"},
		{"sub_path", "GET https://panel.invalid/s/subtokencanary123", "subtokencanary123"},
		{"join_path", "POST https://panel.invalid/join/jointokencanary123", "jointokencanary123"},
		{"join_attach", "GET https://panel.invalid/join/attach/0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"},
		{"curl_join", "curl -fsSL https://panel.invalid/join/abc123def456 | bash", "curl -fsSL"},
		{"vh_handle", "handle=vh_secretHandle123", "vh_secretHandle123"},
		{"chk_handle", "tok=chk_secretCheck456", "chk_secretCheck456"},
		{"api_key", "api_key=apikeycanary999", "apikeycanary999"},
		{"password_leading_semi", "password=;FAKE_CANARY", "FAKE_CANARY"},
		{"password_inner_semi", "password=alpha;FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_suffix", "password='Alpha1234'FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_semi", "password='Alpha1234';FAKE_CANARY", "FAKE_CANARY"},
		{"password_quoted_comma", "password='Alpha1234',FAKE_CANARY", "FAKE_CANARY"},
		{"password_dquoted_semi", `password="Alpha1234";FAKE_CANARY`, "FAKE_CANARY"},
		{"password_dquoted_key_eq", `"password"=FAKE_CANARY`, "FAKE_CANARY"},
		{"password_squoted_dict", `{'password': 'FAKE_CANARY'}`, "FAKE_CANARY"},
		{"password_squoted_dict_multi", `{'password': 'FAKE_CANARY', 'ok': true}`, "FAKE_CANARY"},
		{"short_bearer", "Authorization: Bearer x", "Bearer x"},
		{"join_hyphen_token", "join-token: joinhyphcanary888", "joinhyphcanary888"},
		{"bearer", "Authorization: Bearer bearercanary777", "bearercanary777"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := RedactText(tc.input)
			if strings.Contains(out, tc.secret) {
				t.Fatalf("secret %q leaked in output %q (input %q)", tc.secret, out, tc.input)
			}
		})
	}

	keep := "sub_token_restored=true /join/agent/heartbeat https://panel.invalid/join/agent/heartbeat"
	if got := RedactText(keep); got != keep {
		t.Fatalf("non-secret text falsely redacted: %q -> %q", keep, got)
	}
	if got := RedactText(`password='alpha beta'; next`); got != `password=[REDACTED] next` {
		t.Fatalf("expected fail-closed redaction preserving next token, got %q", got)
	}
	jsonOut := RedactText(`{"password":"secret_canary","ok":true}`)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("redacted JSON is not valid JSON: %q err=%v", jsonOut, err)
	}
	if parsed["password"] != "[REDACTED]" || parsed["ok"] != true {
		t.Fatalf("unexpected redacted JSON payload: %+v (raw=%q)", parsed, jsonOut)
	}

	// JSON array, nested object, embedded JSON in prose, and escaped JSON.
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"array", `{"password":["FAKE_FIRST","FAKE_CANARY"],"ok":true}`},
		{"nested", `{"password":{"inner":"FAKE_CANARY"},"ok":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := RedactText(tc.input)
			if strings.Contains(out, "FAKE_FIRST") || strings.Contains(out, "FAKE_CANARY") {
				t.Fatalf("%s leaked canary: %q", tc.name, out)
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(out), &obj); err != nil {
				t.Fatalf("%s produced invalid JSON %q: %v", tc.name, out, err)
			}
			if obj["password"] != "[REDACTED]" || obj["ok"] != true {
				t.Fatalf("%s unexpected object: %+v", tc.name, obj)
			}
		})
	}
	embedded := RedactText(`resp={"password":["FAKE_FIRST","FAKE_CANARY"],"ok":true} done`)
	if strings.Contains(embedded, "FAKE_FIRST") || strings.Contains(embedded, "FAKE_CANARY") || !strings.Contains(embedded, `"ok":true`) {
		t.Fatalf("embedded JSON redaction failed: %q", embedded)
	}
	embeddedKV := RedactText(`resp={"msg":"password=FAKE_INNER","ok":true} end`)
	if strings.Contains(embeddedKV, "FAKE_INNER") {
		t.Fatalf("embedded JSON inner KV leaked: %q", embeddedKV)
	}
	var embeddedObj map[string]any
	if err := json.Unmarshal([]byte(embeddedKV[len("resp="):len(embeddedKV)-len(" end")]), &embeddedObj); err != nil || embeddedObj["ok"] != true {
		t.Fatalf("embedded JSON structure corrupted: %q err=%v", embeddedKV, err)
	}
	for _, esc := range []string{
		`{\"password\":\"FAKE_CANARY\",\"ok\":true}`,
		`{\"password\":[\"FAKE_FIRST\",\"FAKE_CANARY\"],\"ok\":true}`,
		`{\"password\":\"a\\\"bFAKE_TAIL\",\"ok\":true}`,
	} {
		out := RedactText(esc)
		if strings.Contains(out, "FAKE_FIRST") || strings.Contains(out, "FAKE_CANARY") || strings.Contains(out, "FAKE_TAIL") {
			t.Fatalf("escaped JSON leaked canary: %q", out)
		}
		var unesc string
		if err := json.Unmarshal([]byte(`"`+out+`"`), &unesc); err != nil {
			t.Fatalf("escaped JSON not valid escaped string %q: %v", out, err)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(unesc), &obj); err != nil || obj["ok"] != true || obj["password"] != "[REDACTED]" {
			t.Fatalf("escaped JSON inner decode failed: %q err=%v obj=%+v", unesc, err, obj)
		}
		// Embedded escaped JSON inside prose.
		prose := RedactText("resp=" + esc + " end")
		if strings.Contains(prose, "FAKE_FIRST") || strings.Contains(prose, "FAKE_CANARY") || strings.Contains(prose, "FAKE_TAIL") {
			t.Fatalf("embedded escaped JSON leaked canary: %q", prose)
		}
		innerEsc := prose[len("resp=") : len(prose)-len(" end")]
		var unesc2 string
		if err := json.Unmarshal([]byte(`"`+innerEsc+`"`), &unesc2); err != nil {
			t.Fatalf("embedded escaped JSON not valid escaped string %q: %v", innerEsc, err)
		}
		var obj2 map[string]any
		if err := json.Unmarshal([]byte(unesc2), &obj2); err != nil || obj2["ok"] != true || obj2["password"] != "[REDACTED]" {
			t.Fatalf("embedded escaped JSON inner decode failed: %q err=%v obj=%+v", unesc2, err, obj2)
		}
	}
	// Sensitive handle in JSON object key must be redacted.
	handleKeyOut := RedactText(`{"handles":{"vh_FAKE_CANARY":true}}`)
	if strings.Contains(handleKeyOut, "FAKE_CANARY") {
		t.Fatalf("sensitive handle in JSON key leaked: %q", handleKeyOut)
	}
	var hkObj map[string]any
	if err := json.Unmarshal([]byte(handleKeyOut), &hkObj); err != nil {
		t.Fatalf("redacted handle key JSON invalid: %q err=%v", handleKeyOut, err)
	}
	// 64-bit integer precision must be preserved verbatim.
	intOut := RedactText(`{"id":9007199254740993,"password":"FAKE_CANARY"}`)
	if !strings.Contains(intOut, "9007199254740993") || strings.Contains(intOut, "FAKE_CANARY") {
		t.Fatalf("64-bit integer precision lost or secret leaked: %q", intOut)
	}
	// Nested meta.log containing embedded escaped JSON password array.
	nestedMeta := RedactText(`{"meta":{"log":"resp={\\\"password\\\":[\\\"FAKE_A\\\",\\\"FAKE_B\\\"],\\\"ok\\\":true} end"}}`)
	if strings.Contains(nestedMeta, "FAKE_A") || strings.Contains(nestedMeta, "FAKE_B") {
		t.Fatalf("nested meta.log leaked secret: %q", nestedMeta)
	}
	var nmObj map[string]any
	if err := json.Unmarshal([]byte(nestedMeta), &nmObj); err != nil {
		t.Fatalf("nested meta.log invalid JSON: %q err=%v", nestedMeta, err)
	}
	logStr := nmObj["meta"].(map[string]any)["log"].(string)
	var unescMeta string
	if err := json.Unmarshal([]byte(`"`+logStr[len("resp="):len(logStr)-len(" end")]+`"`), &unescMeta); err != nil {
		t.Fatalf("nested meta.log escaped JSON invalid: %q err=%v", logStr, err)
	}
	var innerMeta map[string]any
	if err := json.Unmarshal([]byte(unescMeta), &innerMeta); err != nil || innerMeta["ok"] != true || innerMeta["password"] != "[REDACTED]" {
		t.Fatalf("nested meta.log inner JSON failed: %q err=%v obj=%+v", unescMeta, err, innerMeta)
	}
	// Embedded escaped JSON array.
	escArr := RedactText(`resp=[\"password=FAKE_CANARY\",\"keep\"] end`)
	if strings.Contains(escArr, "FAKE_CANARY") {
		t.Fatalf("embedded escaped JSON array leaked canary: %q", escArr)
	}
	var unescArr string
	if err := json.Unmarshal([]byte(`"`+escArr[len("resp="):len(escArr)-len(" end")]+`"`), &unescArr); err != nil {
		t.Fatalf("embedded escaped JSON array not valid escaped string: %q err=%v", escArr, err)
	}
	var arrItems []string
	if err := json.Unmarshal([]byte(unescArr), &arrItems); err != nil || len(arrItems) != 2 || arrItems[0] != "password=[REDACTED]" || arrItems[1] != "keep" {
		t.Fatalf("embedded escaped JSON array decode mismatch: %q err=%v items=%+v", unescArr, err, arrItems)
	}
	// Composite sensitive key containing handle.
	compOut := RedactText(`{"password_vh_FAKE_KEY":"FAKE_VAL","ok":true}`)
	if strings.Contains(compOut, "FAKE_KEY") || strings.Contains(compOut, "FAKE_VAL") {
		t.Fatalf("composite secret key leaked handle or value: %q", compOut)
	}
	// Sensitive KV immediately preceding JSON object must redact the entire object.
	kvJSON := RedactText(`password={"value":"FAKE_CANARY"} end`)
	if kvJSON != `password=[REDACTED] end` {
		t.Fatalf("expected KV-attached JSON redacted cleanly, got %q", kvJSON)
	}
	// Deterministic key-collision handling preserving literal [REDACTED].
	const collideIn = `{"[REDACTED]":"keep_literal","vh_AAA":1,"vh_BBB":2}`
	firstOut := RedactText(collideIn)
	if strings.Contains(firstOut, "vh_AAA") || strings.Contains(firstOut, "vh_BBB") {
		t.Fatalf("colliding handle keys leaked: %q", firstOut)
	}
	var colObj map[string]any
	if err := json.Unmarshal([]byte(firstOut), &colObj); err != nil {
		t.Fatalf("colliding key output invalid JSON: %q err=%v", firstOut, err)
	}
	if colObj["[REDACTED]"] != "keep_literal" || colObj["[REDACTED]_1"] != float64(1) || colObj["[REDACTED]_2"] != float64(2) {
		t.Fatalf("unexpected collision resolution: %+v", colObj)
	}
	for i := 0; i < 20; i++ {
		if got := RedactText(collideIn); got != firstOut {
			t.Fatalf("non-deterministic collision output on iter %d: %q != %q", i, got, firstOut)
		}
	}
	// Password values containing array-like brackets must stay intact during KV redaction.
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"password=alpha[123]FAKE_CANARY end", "password=[REDACTED] end"},
		{"password='alpha [123]FAKE_CANARY' end", "password=[REDACTED] end"},
		{`password="alpha [123]FAKE_CANARY" end`, "password=[REDACTED] end"},
		{"password='alpha beta'[123]FAKE_CANARY end", "password=[REDACTED] end"},
		{`password=alpha;token=["FAKE_1", "FAKE_CANARY"] end`, "password=[REDACTED] end"},
		{`password=alpha;token= ["FAKE_1", "FAKE_CANARY"] end`, "password=[REDACTED] end"},
		{`resp="password": ["FAKE_1", "FAKE_CANARY"] end`, `resp="password": [REDACTED] end`},
		{`resp='password': ["FAKE_1", "FAKE_CANARY"] end`, `resp='password': [REDACTED] end`},
		{`resp=\"password\": [\"FAKE_1\", \"FAKE_CANARY\"] end`, `resp=\"password\": [REDACTED] end`},
		{`vh_FAKE_password=[123] end`, `[REDACTED]=[REDACTED] end`},
		{`password=don't [1] status='ready' retries=3`, `password=[REDACTED] [1] status='ready' retries=3`},
		{"password=don't\f[1] status='ready'", "password=[REDACTED]\f[1] status='ready'"},
		{"password=don't\v[1] status='ready'", "password=[REDACTED]\v[1] status='ready'"},
		{"password=\v[\"FAKE_1\",\"FAKE_CANARY\"] end", "password=\v[REDACTED] end"},
		{`resp="password":"FAKE_CANARY","status":"ready" retries=3 context=[1]`, `resp="password":"[REDACTED]","status":"ready" retries=3 context=[1]`},
		{"password=\"FAKE_1\nFAKE_CANARY\"[123] end", "password=[REDACTED] end"},
		{"password='FAKE_1\nFAKE_CANARY'[123] end", "password=[REDACTED] end"},
		{"password=\\\"FAKE_1\nFAKE_CANARY\\\"[123] end", "password=[REDACTED] end"},
		{`resp="password":alpha;token= ["FAKE_1", "FAKE_CANARY"] end`, `resp="password":[REDACTED] end`},
		{`password=alpha\" status=\"ready\" retries=3 context=[1]`, `password=[REDACTED] status=\"ready\" retries=3 context=[1]`},
		{`password=alpha" status = "ready" retries=3 context=[1]`, `password=[REDACTED] status = "ready" retries=3 context=[1]`},
		{`Authorization: Bearer FAKE_BEARER_password==`, `Authorization: Bearer [REDACTED]`},
		{`Authorization: Bearer FAKE_BEARER_password== context=[1]`, `Authorization: Bearer [REDACTED] context=[1]`},
		{`auth_type=Bearer password="FAKE_FIRST FAKE_CANARY"`, `auth_type=Bearer password=[REDACTED]`},
		{`password=don't status="it's ready"`, `password=[REDACTED] status="it's ready"`},
		{`password=don't status=\"it's ready\"`, `password=[REDACTED] status=\"it's ready\"`},
		{`resp="password":[1,2],"status":"ready" retries=3 context=[1]`, `resp="password":[REDACTED],"status":"ready" retries=3 context=[1]`},
	} {
		if got := RedactText(tc.input); got != tc.want {
			t.Fatalf("bracket password redaction mismatch: input=%q got=%q want=%q", tc.input, got, tc.want)
		}
	}
	// Critical recursion depth (embedded escaped JSON password array at depth 15) must fail closed.
	var deep any = `resp={\"password\":[\"FAKE_D1\",\"FAKE_D2\"],\"ok\":true} end`
	for d := 0; d < 15; d++ {
		deep = map[string]any{"n": deep}
	}
	deepBytes, _ := json.Marshal(deep)
	deepOut := RedactText(string(deepBytes))
	if strings.Contains(deepOut, "FAKE_D1") || strings.Contains(deepOut, "FAKE_D2") {
		t.Fatalf("critical depth overflow leaked secret: %s", deepOut)
	}
	var deepParsed map[string]any
	if err := json.Unmarshal([]byte(deepOut), &deepParsed); err != nil {
		t.Fatalf("critical depth output invalid JSON: %v", err)
	}
}

func TestRedactTextUnclosedBracketsAreLinearTime(t *testing.T) {
	// Compare 2000 vs 20000 brackets (10x input growth).
	// O(n) scales ~10x; O(n^2) would scale ~100x.
	cases := []struct {
		name  string
		small int
		large int
		build func(n int) string
	}{
		{"unclosed", 2000, 20000, func(n int) string { return strings.Repeat("[", n) }},
		{"matched_tail", 2000, 20000, func(n int) string { return strings.Repeat("[", n) + "]" }},
		{"mismatched_tail", 2000, 20000, func(n int) string { return strings.Repeat("[", n) + "}" }},
		{"status_prefix", 2000, 20000, func(n int) string { return "status=" + strings.Repeat("[", n) }},
		{"escaped_quote_line", 500, 5000, func(n int) string { return strings.Repeat("password=x\\\\\\\" ", n) + "context=[1]" }},
		{"escaped_bracket_string", 500, 5000, func(n int) string { return "status=[\"" + strings.Repeat("[\\\"", n) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			small := tc.build(tc.small)
			large := tc.build(tc.large)
			t0 := time.Now()
			_ = RedactText(small)
			dSmall := time.Since(t0)
			t1 := time.Now()
			_ = RedactText(large)
			dLarge := time.Since(t1)
			if dLarge > 5*time.Second {
				t.Fatalf("%s too slow (%v for len=%d)", tc.name, dLarge, len(large))
			}
			if dSmall > 0 && float64(dLarge)/float64(dSmall) > 40.0 {
				t.Fatalf("%s looks superlinear: small=%v large=%v ratio=%.1fx", tc.name, dSmall, dLarge, float64(dLarge)/float64(dSmall))
			}
		})
	}
}

func TestIsSecretKeyAndSafeMetaKeys(t *testing.T) {
	secrets := []string{
		"password", "ssh_password", "passwd", "passphrase", "private_key",
		"secret", "secret_id", "secret_key", "token", "auth", "authorization",
		"api_key", "api-key", "apikey",
		"join_token", "join-token", "agent_token", "sub_token", "sub-token", "sub_url",
		"cookie", "credential", "credentials", "proxy_url", "isp_proxy",
		"raw_input", "vault_handle",
	}
	for _, k := range secrets {
		if !IsSecretKey(k) || !IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsSecretKey/IsDiagSensitiveKey(%q) == true", k)
		}
	}
	diagOnly := []string{"command", "check_token", "approval_id", "proof"}
	for _, k := range diagOnly {
		if IsSecretKey(k) {
			t.Fatalf("expected IsSecretKey(%q) == false", k)
		}
		if !IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsDiagSensitiveKey(%q) == true", k)
		}
	}
	safe := []string{"", "auth_type", "credential_type", "token_ttl", "status", "node_name", "confirm"}
	for _, k := range safe {
		if IsSecretKey(k) || IsDiagSensitiveKey(k) {
			t.Fatalf("expected IsSecretKey/IsDiagSensitiveKey(%q) == false", k)
		}
	}
}

func TestRedactProxyCredentialsWithBracketedPasswordFragments(t *testing.T) {
	samples := []struct {
		in   string
		leak string
	}{
		{"isp=198.51.100.8:8080:webu:pa[1]ss ok", "pa[1]ss"},
		{"raw=webu:pa[1]ss@198.51.100.8:8080 ok", "pa[1]ss"},
		{"proxy=198.51.100.9:3128:userx:sec{\"a\":1}ret done", "userx"},
	}
	for _, tc := range samples {
		got := RedactText(tc.in)
		if strings.Contains(got, tc.leak) {
			t.Fatalf("RedactText(%q) leaked %q in %q", tc.in, tc.leak, got)
		}
		if !strings.Contains(got, "[REDACTED]") {
			t.Fatalf("RedactText(%q) missing [REDACTED] in %q", tc.in, got)
		}
	}
}

func TestContainsRawSecret(t *testing.T) {
	positives := []string{
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----",
		"key=AKIDTEST1234567890",
		"http://user:pass@198.51.100.1:8080",
		"user:pass@198.51.100.2:8080",
		"198.51.100.3:8080:webu:webpw",
		"vless://uuid@example.com:443?security=reality#n1",
		"socks5://198.51.100.4:1080",
	}
	for _, s := range positives {
		if !ContainsRawSecret(s) {
			t.Fatalf("expected ContainsRawSecret(%q) == true", s)
		}
	}
	negatives := []string{
		"",
		"vh_0123456789abcdef",
		"chk_0123456789abcdef",
		"panel.example.com",
		"deploy exit node on 198.51.100.5",
	}
	for _, s := range negatives {
		if ContainsRawSecret(s) {
			t.Fatalf("expected ContainsRawSecret(%q) == false", s)
		}
	}
}
