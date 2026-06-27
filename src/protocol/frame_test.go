package protocol

import "testing"

// 迁移到 yamux 后，protocol 仅保留握手阶段的帧类型常量。
func TestHandshakeConstants(t *testing.T) {
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"AUTH_REQ", AUTH_REQ, 0x0},
		{"AUTH_RES", AUTH_RES, 0x1},
		{"TUNNEL_REQ", TUNNEL_REQ, 0xa6},
		{"TUNNEL_RES", TUNNEL_RES, 0xa9},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = 0x%x, want 0x%x", c.name, c.got, c.want)
		}
	}
}
