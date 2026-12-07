# PowerShell: Windows 宝塔 443 SNI 预分流配置助手（管理员模式执行）
$ConfPath = @("C:\BtSoft\nginx\conf\nginx.conf", "C:\www\server\nginx\conf\nginx.conf", "D:\BtSoft\nginx\conf\nginx.conf") | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $ConfPath) { Write-Host "[warn] 未在默认路径找到宝塔 Nginx 配置，请手动指定。" -ForegroundColor Yellow; exit 1 }
$BakPath = "$ConfPath.bak-sni-$(Get-Date -Format 'yyyyMMddHHmmss')"
Copy-Item $ConfPath $BakPath; Write-Host "[ok] 已备份: $BakPath" -ForegroundColor Green
$StreamConf = @"

# >>> sing-box reality sni multiplexer >>>
stream { map `$ssl_preread_server_name `$backend_router { www.microsoft.com 127.0.0.1:8443; default 127.0.0.1:10443; } server { listen 443; proxy_pass `$backend_router; ssl_preread on; } }
# <<< sing-box reality sni multiplexer <<<
"@
if ((Get-Content $ConfPath -Raw) -match "singbox_reality|backend_router") { Write-Host "[info] 已存在 Stream 分流规则，跳过。" -ForegroundColor Cyan }
else { Add-Content -Path $ConfPath -Value $StreamConf; Write-Host "[ok] 已追加 Stream 预分流规则。" -ForegroundColor Green }
Write-Host "后续步骤: 1) 将宝塔 443 站点改为 10443  2) nginx -t  3) nginx -s reload" -ForegroundColor Yellow
