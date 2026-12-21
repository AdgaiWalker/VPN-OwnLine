package agent

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// Plan is declarative. An intent never authorizes an operation, supplies a
// hostname or chooses a command. Only facts observed by OwnLine set Verified.
type Plan struct {
	Goal     string   `json:"goal"`
	Existing bool     `json:"existing_requested"`
	Verified bool     `json:"existing_verified"`
	Purchase bool     `json:"purchase"`
	Steps    []string `json:"steps"`
	Digest   string   `json:"plan_digest"`
}

func digest(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func PlanIntent(intent string, verified bool) Plan {
	text := strings.ToLower(intent)
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(text, word) {
				return true
			}
		}
		return false
	}
	device := has("iphone", "手机", "小火箭", "shadowrocket", "扫码", "设备", "ipad", "pair device")
	existing := has("已经能用", "已经可以用", "已经有节点", "已部署", "已安装", "已有节点", "已有线路", "已有面板", "现有", "原来的", "只想接", "也能用", "不重装", "不要重装", "existing", "already works", "already connected")
	deploy := has("新装", "新购", "新买", "买了", "空白", "新服务器", "新 vps", "新vps", "部署", "安装", "搭建", "deploy", "install", "new vps") && !existing && !has("不要部署", "无需部署", "不安装", "不部署", "don't install")
	p := Plan{Existing: existing, Verified: verified}
	switch {
	case (verified || existing || !deploy) && device:
		p.Goal = "pair_device"
		p.Steps = []string{"connect_existing_node", "pair_device", "verify_egress"}
	case existing || (verified && !deploy):
		p.Goal = "connect_existing_node"
		p.Steps = []string{"connect_existing_node", "verify_egress"}
	case deploy:
		p.Goal = "deploy_node"
		p.Steps = []string{"deploy_node", "verify_egress"}
		if device {
			p.Steps = []string{"deploy_node", "pair_device", "verify_egress"}
		}
	case has("检查", "状态", "诊断", "check", "status", "diagnose"):
		p.Goal = "inspect"
		p.Steps = []string{"doctor", "status"}
	default:
		p.Goal = "clarify_resources"
		p.Steps = []string{}
	}
	p.Digest = digest("v1/" + p.Goal + "/" + strings.Join(p.Steps, ","))
	return p
}
