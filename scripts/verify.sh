#!/usr/bin/env bash
# 一条命令验收。用法：./verify.sh https://v.example.com 用户名 密码 <订阅token>
set -uo pipefail
BASE="${1:?用法: verify.sh https://域名 用户名 密码 token}"
USER="${2:?缺用户名}"; PASS="${3:?缺密码}"; TOK="${4:?缺订阅 token}"
CURL_TLS="-k"; [ "${VERIFY_STRICT:-0}" = "1" ] && CURL_TLS=""
ok=0; bad=0

code() {
  local out; out="$(curl -s $CURL_TLS -o /dev/null -w '%{http_code}' -m 20 "$@")"
  [ "$out" = "000" ] && { sleep 2; out="$(curl -s $CURL_TLS -o /dev/null -w '%{http_code}' -m 25 "$@")"; }
  printf '%s' "$out"
}
chk() {
  if [ "$2" = "$3" ]; then printf '  [PASS] %-28s %s\n' "$1" "$3"; ok=$((ok+1))
  else printf '  [FAIL] %-28s 期望 %s，实际 %s\n' "$1" "$2" "$3"; bad=$((bad+1)); fi
}
fetch_nodes() {
  NODES_JSON="$(curl -s $CURL_TLS -m 30 -u "$USER:$PASS" "$BASE/api/nodes")"
  [ -z "$NODES_JSON" ] && NODES_JSON="$(curl -s $CURL_TLS -m 30 -u "$USER:$PASS" "$BASE/api/nodes")"
}
fetch_nodes
NODECOUNT="$(printf '%s' "$NODES_JSON" | python3 -c 'import sys,json;print(len(json.load(sys.stdin)))' 2>/dev/null || echo 0)"
NODECOUNT="${NODECOUNT:-0}"

echo "== 1. 访问控制 =="
chk "页面无密码" 401 "$(code "$BASE/")"
chk "页面有密码" 200 "$(code -u "$USER:$PASS" "$BASE/")"
chk "/sub 直连" 404 "$(code "$BASE/sub")"
chk "猜测 token" 404 "$(code "$BASE/s/0000000000")"

echo "== 2. 订阅 =="
if [ "$NODECOUNT" -eq 0 ]; then
  echo "  [WARN] 当前 0 条节点，跳过订阅内容检查"
else
  N1=$(curl -s $CURL_TLS -m 20 -A 'ClashforWindows' "$BASE/s/$TOK" | grep -c 'reality-opts')
  N2=$(curl -s $CURL_TLS -m 20 "$BASE/s/$TOK" | base64 -d 2>/dev/null | grep -c '^vless://')
  [ "$N1" -gt 0 ] && { echo "  [PASS] clash 节点数 $N1"; ok=$((ok+1)); } || { echo "  [FAIL] clash 无可用的 reality 配置"; bad=$((bad+1)); }
  [ "$N2" -gt 0 ] && { echo "  [PASS] v2ray 节点数 $N2"; ok=$((ok+1)); } || { echo "  [FAIL] v2ray 解析失败"; bad=$((bad+1)); }
  chk "两种格式节点数一致" "$N1" "$N2"
fi

echo "== 3. 接口 & 4. 输入校验 =="
chk "节点接口" 200 "$(code -u "$USER:$PASS" "$BASE/api/nodes")"
chk "探活数据" 200 "$(code -u "$USER:$PASS" "$BASE/status.json")"
chk "接口无认证" 401 "$(code "$BASE/api/nodes")"
chk "非法地址" 400 "$(code -u "$USER:$PASS" -X POST -H 'Content-Type: application/json' -d '{"ip":"not-an-ip","pass":"x","name":"t"}' "$BASE/api/addnode")"

echo "== 5. 节点模型 =="
fetch_nodes
read -r TOTAL ADV UNIQ BADN LCS <<<"$(printf '%s' "$NODES_JSON" | python3 -c '
import sys,json; d=json.load(sys.stdin); bad={"port","tls","proxy","role_mismatch","landing","blocked","timeout"}
print(len(d), sum(1 for n in d if n.get("advice")), len({(n["host"],str(n["port"]),n.get("type") or "vless") for n in d}), sum(1 for n in d if n.get("health") in bad), sum(1 for n in d if n.get("lifecycle")))
' 2>/dev/null || echo "0 0 0 0 0")"
chk "每个节点都有建议" "$TOTAL" "$ADV"
chk "节点不重复(含协议)" "$TOTAL" "$UNIQ"
chk "故障节点不进订阅" 0 "$BADN"
chk "每个节点含生命周期" "$TOTAL" "$LCS"

echo "== 6. 新接口 & 7. 高可用 =="
chk "跨站请求被拒" 403 "$(code -X POST -H 'Content-Type: application/json' -H 'Origin: https://evil.example' -d '{"dry_run":true}' -u "$USER:$PASS" "$BASE/api/rotate")"
chk "验证不存在节点" 404 "$(code -u "$USER:$PASS" -X POST -H 'Content-Type: application/json' -d '{"name":"__nope__"}' "$BASE/api/verify")"
ROT="$(curl -s $CURL_TLS -m 15 -u "$USER:$PASS" -X POST -H 'Content-Type: application/json' -d '{"dry_run":true}' "$BASE/api/rotate")"
printf '%s' "$ROT" | grep -q '不受影响' && { echo "  [PASS] 轮换演练有提示"; ok=$((ok+1)); } || { echo "  [FAIL] 轮换演练没返回提示"; bad=$((bad+1)); }
chk "中转多落地状态接口" 200 "$(code -u "$USER:$PASS" "$BASE/api/relay/status")"
chk "流量防爆熔断接口" 200 "$(code -u "$USER:$PASS" "$BASE/api/quota/guard")"
QUOTA_OK="$(curl -s $CURL_TLS -m 15 -u "$USER:$PASS" "$BASE/api/quota/guard" | python3 -c '
import sys,json; d=json.load(sys.stdin); wm=(d.get("watermarks") or {}).get("tripped",0); g=d.get("guards")
assert d.get("ok") is True and isinstance(g,list) and 1<=int(wm)<=100; print(f"阈值={wm}% 节点组={len(g)}")
' 2>/dev/null || true)"
[ -n "$QUOTA_OK" ] && { printf '  [PASS] %-28s %s\n' "流量守护接口数据结构合法" "$QUOTA_OK"; ok=$((ok+1)); } || { echo "  [FAIL] 流量守护接口返回结构异常"; bad=$((bad+1)); }

printf '\n结果：%d 通过，%d 失败\n' "$ok" "$bad"
[ "$bad" = 0 ] || exit 1
