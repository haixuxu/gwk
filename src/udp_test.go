package gwk

import (
	"net"
	"testing"
)

// 地址头编解码属于包内单元测试，与被测的非导出函数同目录存放。
func TestUDPAddrRoundTrip(t *testing.T) {
	cases := []*net.UDPAddr{
		{IP: net.ParseIP("127.0.0.1"), Port: 8080},
		{IP: net.ParseIP("10.0.0.255"), Port: 1},
		{IP: net.ParseIP("192.168.1.1"), Port: 65535},
		{IP: net.ParseIP("0.0.0.0"), Port: 0},
	}
	for _, want := range cases {
		buf := buildUDPAddr(want)
		if len(buf) != 6 {
			t.Fatalf("addr header len = %d, want 6", len(buf))
		}
		got := parseUDPAddr(buf)
		if !got.IP.Equal(want.IP) || got.Port != want.Port {
			t.Fatalf("round trip mismatch: got %v, want %v", got, want)
		}
	}
}
