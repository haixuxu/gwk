package prepare

import (
	"github/xuxihai123/go-gwk/v1/src/transport"
	"github/xuxihai123/go-gwk/v1/src/types"
	"net"
	"strings"
	"testing"
)

func newPair(t *testing.T) (*transport.TcpTransport, *transport.TcpTransport) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	ch := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		ch <- c
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	server := <-ch
	return transport.WrapConn(client), transport.WrapConn(server)
}

func TestTunnelTcpSuccess(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	var got *types.TunnelOpts
	go HandleTunnelRes(srv, func(opt *types.TunnelOpts) *types.StatusMsg {
		got = opt
		return &types.StatusMsg{Status: types.STATUS_OK, Message: "tcp://127.0.0.1:8080"}
	})

	opts := &types.TunnelOpts{Name: "web1", Type: "tcp", RemotePort: 8080}
	msg, err := HandleTunnelReq(cli, opts)
	if err != nil {
		t.Fatalf("tunnel req: %v", err)
	}
	if !strings.HasPrefix(msg, "tcp://") {
		t.Fatalf("unexpected msg: %s", msg)
	}
	if got == nil || got.Name != "web1" || got.Type != "tcp" || got.RemotePort != 8080 {
		t.Fatalf("server tunnel opts mismatch: %+v", got)
	}
}

func TestTunnelWebSuccess(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	var got *types.TunnelOpts
	go HandleTunnelRes(srv, func(opt *types.TunnelOpts) *types.StatusMsg {
		got = opt
		return &types.StatusMsg{Status: types.STATUS_OK, Message: "http://demo.example.com"}
	})

	opts := &types.TunnelOpts{Name: "site", Type: "web", Subdomain: "demo"}
	msg, err := HandleTunnelReq(cli, opts)
	if err != nil {
		t.Fatalf("tunnel req: %v", err)
	}
	if !strings.HasPrefix(msg, "http://") {
		t.Fatalf("unexpected msg: %s", msg)
	}
	if got == nil || got.Subdomain != "demo" || got.Type != "web" {
		t.Fatalf("server tunnel opts mismatch: %+v", got)
	}
}

func TestTunnelUdpSuccess(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	var got *types.TunnelOpts
	go HandleTunnelRes(srv, func(opt *types.TunnelOpts) *types.StatusMsg {
		got = opt
		return &types.StatusMsg{Status: types.STATUS_OK, Message: "udp://127.0.0.1:9090"}
	})

	opts := &types.TunnelOpts{Name: "dns", Type: "udp", RemotePort: 9090}
	msg, err := HandleTunnelReq(cli, opts)
	if err != nil {
		t.Fatalf("tunnel req: %v", err)
	}
	if !strings.HasPrefix(msg, "udp://") {
		t.Fatalf("unexpected msg: %s", msg)
	}
	if got == nil || got.Name != "dns" || got.Type != "udp" || got.RemotePort != 9090 {
		t.Fatalf("server tunnel opts mismatch: %+v", got)
	}
}

func TestTunnelRejected(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	go HandleTunnelRes(srv, func(opt *types.TunnelOpts) *types.StatusMsg {
		return &types.StatusMsg{Status: types.STATUS_FAILED, Message: "port in use"}
	})

	opts := &types.TunnelOpts{Name: "web1", Type: "tcp", RemotePort: 8080}
	if _, err := HandleTunnelReq(cli, opts); err == nil {
		t.Fatal("expected rejection error, got nil")
	}
}

func TestTunnelConnDrop(t *testing.T) {
	cli, srv := newPair(t)
	srv.Close()

	opts := &types.TunnelOpts{Name: "web1", Type: "tcp", RemotePort: 8080}
	if _, err := HandleTunnelReq(cli, opts); err == nil {
		t.Fatal("expected error when server dropped, got nil")
	}
	cli.Close()
}
