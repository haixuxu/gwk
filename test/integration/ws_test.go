package integration

import (
	"bytes"
	"crypto/rand"
	"fmt"
	gwk "github/xuxihai123/go-gwk/v1/src"
	"github/xuxihai123/go-gwk/v1/src/auth"
	"github/xuxihai123/go-gwk/v1/src/prepare"
	"github/xuxihai123/go-gwk/v1/src/relay"
	"github/xuxihai123/go-gwk/v1/src/session"
	"github/xuxihai123/go-gwk/v1/src/transport"
	"github/xuxihai123/go-gwk/v1/src/types"
	"net"
	"testing"
	"time"
)

// startGwkWsServer 启动一个以 websocket 为控制/隧道通道的 gwkd 服务端（可自定义 token）。
func startGwkWsServer(t *testing.T, token string) (*gwk.Server, int, func()) {
	t.Helper()
	srv := gwk.NewServer(&types.ServerOpts{
		LogLevel:   "error",
		ServerHost: "127.0.0.1",
		Transport:  "ws",
		Path:       "/websocket",
		Token:      token,
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ws server listen: %v", err)
	}
	go srv.ServeWs(ln)
	return srv, ln.Addr().(*net.TCPAddr).Port, func() { ln.Close() }
}

// runWsClient 通过 websocket 完成握手并建立 yamux 客户端会话，把 accept 到的流中继到本地 TCP 服务。
func runWsClient(t *testing.T, ctrlPort int, token string, tunopts *types.TunnelOpts) (string, func()) {
	t.Helper()
	url := fmt.Sprintf("ws://127.0.0.1:%d/websocket", ctrlPort)
	tsport, err := transport.NewWsTransport(url, transport.WsDialOpts{})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	if err := auth.HandleAuthReq(tsport, token); err != nil {
		tsport.Close()
		t.Fatalf("ws auth: %v", err)
	}
	msg, err := prepare.HandleTunnelReq(tsport, tunopts)
	if err != nil {
		tsport.Close()
		t.Fatalf("ws tunnel req: %v", err)
	}
	sess, err := session.Client(tsport.RawConn())
	if err != nil {
		tsport.Close()
		t.Fatalf("ws session: %v", err)
	}
	go func() {
		for {
			stream, err := sess.Accept()
			if err != nil {
				return
			}
			go func(st net.Conn) {
				defer st.Close()
				local, err := net.DialTimeout("tcp",
					fmt.Sprintf("127.0.0.1:%d", tunopts.LocalPort), 5*time.Second)
				if err != nil {
					return
				}
				defer local.Close()
				relay.Relay(local, st)
			}(stream)
		}
	}()
	return msg, func() { sess.Close(); tsport.Close() }
}

// TestWsTcpTunnelE2E 验证：websocket 传输下，完整握手 + yamux 会话 + TCP 中继可用。
// 这是 gwk 替代 frp（WSS 伪装跨境隧道）的关键能力验证。
func TestWsTcpTunnelE2E(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkWsServer(t, "mytoken:secret123")
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runWsClient(t, ctrlPort, "mytoken:secret123", tunopts)
	defer stop()

	remotePort := remotePortFromMsg(t, msg)

	payload := []byte("hello gwk over websocket transport")
	if got := roundTrip(t, remotePort, payload); !bytes.Equal(got, payload) {
		t.Fatalf("ws echo mismatch: got %q", string(got))
	}
}

// TestWsTcpTunnelLargePayload 验证 websocket 传输跨多帧的大数据中继正确（流量控制 + 跨消息拼接）。
func TestWsTcpTunnelLargePayload(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	// token 留空时服务端回退默认值，客户端也用默认值
	_, ctrlPort, srvClose := startGwkWsServer(t, "")
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runWsClient(t, ctrlPort, types.DefaultToken, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	payload := make([]byte, 1024*1024)
	rand.Read(payload)
	if got := roundTrip(t, remotePort, payload); !bytes.Equal(got, payload) {
		t.Fatalf("ws large echo mismatch: got %d bytes want %d", len(got), len(payload))
	}
}

// TestWsAuthWrongToken 验证：websocket 传输下 token 不匹配会被服务端拒绝。
func TestWsAuthWrongToken(t *testing.T) {
	_, ctrlPort, srvClose := startGwkWsServer(t, "right:token")
	defer srvClose()

	url := fmt.Sprintf("ws://127.0.0.1:%d/websocket", ctrlPort)
	tsport, err := transport.NewWsTransport(url, transport.WsDialOpts{})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer tsport.Close()
	if err := auth.HandleAuthReq(tsport, "wrong:token"); err == nil {
		t.Fatal("expected auth failure over ws, got nil")
	}
}
