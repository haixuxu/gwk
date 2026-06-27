package types

import "testing"

func TestGetTypeByNo(t *testing.T) {
	if got := GetTypeByNo(0x1); got != "tcp" {
		t.Fatalf("GetTypeByNo(0x1) = %q, want tcp", got)
	}
	if got := GetTypeByNo(0x2); got != "web" {
		t.Fatalf("GetTypeByNo(0x2) = %q, want web", got)
	}
	if got := GetTypeByNo(0x3); got != "udp" {
		t.Fatalf("GetTypeByNo(0x3) = %q, want udp", got)
	}
	// 其它未知值归类为 web
	if got := GetTypeByNo(0xff); got != "web" {
		t.Fatalf("GetTypeByNo(0xff) = %q, want web", got)
	}
}

func TestGetTypeNo(t *testing.T) {
	cases := []struct {
		typ  string
		want uint8
	}{
		{"tcp", 0x1},
		{"web", 0x2},
		{"udp", 0x3},
		{"stcp", 0x2}, // 未知类型回落为 web(0x2)
	}
	for _, c := range cases {
		opts := &TunnelOpts{Type: c.typ}
		if got := opts.GetTypeNo(); got != c.want {
			t.Errorf("Type=%q GetTypeNo() = 0x%x, want 0x%x", c.typ, got, c.want)
		}
	}
}

// TestTypeNoRoundTrip 验证 tcp/web/udp 类型经过编号转换后可还原。
func TestTypeNoRoundTrip(t *testing.T) {
	for _, typ := range []string{"tcp", "web", "udp"} {
		opts := &TunnelOpts{Type: typ}
		no := opts.GetTypeNo()
		if back := GetTypeByNo(no); back != typ {
			t.Errorf("round trip %q -> 0x%x -> %q", typ, no, back)
		}
	}
}

func TestStatusConstants(t *testing.T) {
	if STATUS_OK != 0x1 {
		t.Errorf("STATUS_OK = 0x%x, want 0x1", STATUS_OK)
	}
	if STATUS_FAILED != 0x2 {
		t.Errorf("STATUS_FAILED = 0x%x, want 0x2", STATUS_FAILED)
	}
}
