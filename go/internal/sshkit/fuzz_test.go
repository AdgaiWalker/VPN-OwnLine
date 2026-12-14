package sshkit

import "testing"

func FuzzParsePaste(f *testing.F) {
	f.Add("root@203.0.113.10:2222")
	f.Add("ssh -p 2200 ubuntu@198.51.100.5\nPassword: DemoPassword123")
	f.Add("IP: 203.0.113.99 端口 22 用户 root 密码 Abc#123456")
	f.Add("http://[2001:db8::1]:8080")
	f.Add("")

	f.Fuzz(func(t *testing.T, input string) {
		res := ParseServerInput(input)
		if res.Port < 0 || res.Port > 65535 {
			t.Fatalf("out of range port %d for input %q", res.Port, input)
		}
	})
}
