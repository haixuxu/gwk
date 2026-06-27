package auth

import (
	"github/xuxihai123/go-gwk/v1/src/transport"
	"github/xuxihai123/go-gwk/v1/src/types"
	"net"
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

func TestAuthSuccess(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	go HandleAuthRes(srv, func(authstr string) *types.StatusMsg {
		if authstr == "test:test123" {
			return &types.StatusMsg{Status: types.STATUS_OK, Message: "success"}
		}
		return &types.StatusMsg{Status: types.STATUS_FAILED, Message: "bad"}
	})

	if err := HandleAuthReq(cli, "test:test123"); err != nil {
		t.Fatalf("expected auth ok, got %v", err)
	}
}

func TestAuthWrongToken(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	var gotAuth string
	go HandleAuthRes(srv, func(authstr string) *types.StatusMsg {
		gotAuth = authstr
		return &types.StatusMsg{Status: types.STATUS_FAILED, Message: "user/pass error!"}
	})

	if err := HandleAuthReq(cli, "wrong:token"); err == nil {
		t.Fatal("expected auth failure error, got nil")
	}
	if gotAuth != "wrong:token" {
		t.Fatalf("server got auth %q", gotAuth)
	}
}

func TestAuthConnDropOnReq(t *testing.T) {
	cli, srv := newPair(t)
	// 服务端在收到 REQ 前直接断开
	srv.Close()

	if err := HandleAuthReq(cli, "test:test123"); err == nil {
		t.Fatal("expected error when server dropped, got nil")
	}
	cli.Close()
}

// TestAuthConnDropOnRes 验证：服务端收到 REQ 后但发 RES 前断开，客户端应报错。
func TestAuthConnDropOnRes(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()

	go func() {
		// 读取客户端的 AUTH_REQ 后直接断开，不回复 RES
		if _, err := srv.ReadPacket(); err != nil {
			return
		}
		srv.Close()
	}()

	if err := HandleAuthReq(cli, "test:test123"); err == nil {
		t.Fatal("expected error when server dropped before RES, got nil")
	}
}

// TestHandleAuthResProtocolErr 验证：服务端收到非 AUTH_REQ 帧时返回 error。
func TestHandleAuthResProtocolErr(t *testing.T) {
	cli, srv := newPair(t)
	defer cli.Close()
	defer srv.Close()

	// 客户端发一个错误类型的首字节帧
	go cli.SendPacket([]byte{0xff, 0x0, 't'})

	if err := HandleAuthRes(srv, func(string) *types.StatusMsg {
		return &types.StatusMsg{Status: types.STATUS_OK}
	}); err == nil {
		t.Fatal("expected protocol error for bad frame type, got nil")
	}
}
