package transport

import (
	"bytes"
	"crypto/rand"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// newWsPair 在 loopback 上建立一对 WebSocket 控制连接（服务端 AcceptWs + 客户端 NewWsTransport），
// 返回的两个 TcpTransport 接口与裸 TCP 版本完全一致，可复用全套帧收发测试。
func newWsPair(t *testing.T) (*TcpTransport, *TcpTransport, func()) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srvCh := make(chan *TcpTransport, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/websocket", func(w http.ResponseWriter, r *http.Request) {
		ts, err := AcceptWs(w, r)
		if err != nil {
			t.Errorf("AcceptWs: %v", err)
			return
		}
		srvCh <- ts
	})

	httpSrv := &http.Server{Handler: mux}
	go httpSrv.Serve(ln)

	// 等待 HTTP 服务就绪
	time.Sleep(10 * time.Millisecond)

	url := "ws://" + ln.Addr().String() + "/websocket"
	cli, err := NewWsTransport(url, WsDialOpts{})
	if err != nil {
		ln.Close()
		t.Fatalf("NewWsTransport: %v", err)
	}

	srv := <-srvCh
	cleanup := func() {
		cli.Close()
		srv.Close()
		httpSrv.Close()
		ln.Close()
	}
	return cli, srv, cleanup
}

func TestWsSendRecvSmall(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	payload := bytes.Repeat([]byte("ws"), 64)
	go cli.SendPacket(payload)

	got, err := srv.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes", len(got))
	}
}

func TestWsSendRecvLarge(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	payload := make([]byte, 60000)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand: %v", err)
	}
	go cli.SendPacket(payload)

	got, err := srv.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("large payload mismatch: got %d, want %d", len(got), len(payload))
	}
}

func TestWsSendRecvMultiple(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	sizes := []int{1, 2, 7, 33, 100, 255, 256, 1000, 4096}
	go func() {
		for _, n := range sizes {
			cli.SendPacket(bytes.Repeat([]byte{byte(n)}, n))
		}
	}()

	for i, n := range sizes {
		got, err := srv.ReadPacket()
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if len(got) != n {
			t.Fatalf("packet %d: got len %d want %d", i, len(got), n)
		}
		if n > 0 && got[0] != byte(n) {
			t.Fatalf("packet %d: content mismatch", i)
		}
	}
}

// TestWsBidirectional 验证双向独立收发不互相干扰。
func TestWsBidirectional(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	var wg sync.WaitGroup
	wg.Add(2)

	// c → s
	go func() {
		defer wg.Done()
		cli.SendPacket([]byte("from-client"))
	}()
	go func() {
		defer wg.Done()
		got, err := srv.ReadPacket()
		if err != nil {
			t.Errorf("c->s read: %v", err)
			return
		}
		if string(got) != "from-client" {
			t.Errorf("c->s: got %q", got)
		}
	}()
	wg.Wait()

	wg.Add(2)
	// s → c
	go func() {
		defer wg.Done()
		srv.SendPacket([]byte("from-server"))
	}()
	go func() {
		defer wg.Done()
		got, err := cli.ReadPacket()
		if err != nil {
			t.Errorf("s->c read: %v", err)
			return
		}
		if string(got) != "from-server" {
			t.Errorf("s->c: got %q", got)
		}
	}()
	wg.Wait()
}

// TestWsClose 验证客户端关闭后服务端读取应返回 error。
func TestWsClose(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	go func() {
		time.Sleep(20 * time.Millisecond)
		cli.Close()
	}()

	if _, err := srv.ReadPacket(); err == nil {
		t.Fatal("expected error after peer closed, got nil")
	}
}

// TestWsServerClose 验证服务端关闭后客户端读取应返回 error。
func TestWsServerClose(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	go func() {
		time.Sleep(20 * time.Millisecond)
		srv.Close()
	}()

	if _, err := cli.ReadPacket(); err == nil {
		t.Fatal("expected error after server closed, got nil")
	}
}

// TestWsRawConn 验证 RawConn() 返回非 nil，可交给 yamux 接管。
func TestWsRawConn(t *testing.T) {
	cli, _, cleanup := newWsPair(t)
	defer cleanup()

	if cli.RawConn() == nil {
		t.Fatal("RawConn returned nil for ws transport")
	}
}

// TestNewWsTransportDialErr 验证连接不存在的地址时立即返回 error。
func TestNewWsTransportDialErr(t *testing.T) {
	if _, err := NewWsTransport("ws://127.0.0.1:1/ws", WsDialOpts{}); err == nil {
		t.Fatal("expected dial error for closed port, got nil")
	}
}

// TestWsConcurrentWrite 验证并发写入不产生帧混淆（小帧，WS 每条 Send 原子）。
func TestWsConcurrentWrite(t *testing.T) {
	cli, srv, cleanup := newWsPair(t)
	defer cleanup()

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			cli.SendPacket([]byte{byte(id)})
		}(i)
	}

	seen := make(map[byte]bool)
	for i := 0; i < n; i++ {
		got, err := srv.ReadPacket()
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1-byte frame, got %d", len(got))
		}
		seen[got[0]] = true
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("expected %d distinct frames, got %d", n, len(seen))
	}
}
