package transport

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"
)

// newConnPair 通过 loopback 建立一对真实 TCP 连接，便于触发 TCP 分片。
func newConnPair(t *testing.T) (*TcpTransport, *TcpTransport) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := ln.Accept()
		ch <- result{c, err}
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatalf("accept: %v", r.err)
	}
	return WrapConn(client), WrapConn(r.conn)
}

func TestSendRecvSmall(t *testing.T) {
	a, b := newConnPair(t)
	defer a.Close()
	defer b.Close()

	payload := bytes.Repeat([]byte("x"), 128)
	go a.SendPacket(payload)

	got, err := b.ReadPacket()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes", len(got))
	}
}

// TestSendRecvLarge 验证 B1 修复：单帧跨 TCP 分片后仍能完整读取。
func TestSendRecvLarge(t *testing.T) {
	a, b := newConnPair(t)
	defer a.Close()
	defer b.Close()

	payload := make([]byte, 60000)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand: %v", err)
	}
	go a.SendPacket(payload)

	got, err := b.ReadPacket()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("large payload mismatch: got %d, want %d", len(got), len(payload))
	}
}

func TestSendRecvMultiple(t *testing.T) {
	a, b := newConnPair(t)
	defer a.Close()
	defer b.Close()

	sizes := []int{1, 2, 7, 33, 100, 255, 256, 1000, 4096, 9000,
		17, 64, 128, 512, 2048, 3, 5, 11, 777, 8888}
	go func() {
		for _, n := range sizes {
			a.SendPacket(bytes.Repeat([]byte{byte(n)}, n))
		}
	}()

	for i, n := range sizes {
		got, err := b.ReadPacket()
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

func TestConcurrentWrite(t *testing.T) {
	a, b := newConnPair(t)
	defer a.Close()
	defer b.Close()

	const n = 10
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// 小帧在 loopback 上的 Write 是原子的，不会交错
			a.SendPacket([]byte{byte(id)})
		}(i)
	}

	seen := make(map[byte]bool)
	for i := 0; i < n; i++ {
		got, err := b.ReadPacket()
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 byte frame, got %d", len(got))
		}
		seen[got[0]] = true
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("expected %d distinct frames, got %d", n, len(seen))
	}
}

func TestConnClose(t *testing.T) {
	a, b := newConnPair(t)
	defer b.Close()

	go func() {
		time.Sleep(20 * time.Millisecond)
		a.Close()
	}()

	if _, err := b.ReadPacket(); err == nil {
		t.Fatal("expected error after peer closed, got nil")
	}
}

// TestRawConn 验证 RawConn 返回握手时所用的底层连接，可继续读写交给 yamux。
func TestRawConn(t *testing.T) {
	a, b := newConnPair(t)
	defer a.Close()
	defer b.Close()

	raw := a.RawConn()
	if raw == nil {
		t.Fatal("RawConn returned nil")
	}
	// 在 raw conn 上直接写裸字节，对端应原样收到
	go raw.Write([]byte("rawbytes"))
	buf := make([]byte, 8)
	if _, err := io.ReadFull(b.RawConn(), buf); err != nil {
		t.Fatalf("read raw: %v", err)
	}
	if string(buf) != "rawbytes" {
		t.Fatalf("raw conn data mismatch: %q", string(buf))
	}
}

func TestNewTcpTransport(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()

	addr := ln.Addr().(*net.TCPAddr)
	tsport, err := NewTcpTransport("127.0.0.1", strconv.Itoa(addr.Port))
	if err != nil {
		t.Fatalf("NewTcpTransport: %v", err)
	}
	defer tsport.Close()

	srvConn := <-accepted
	defer srvConn.Close()

	go tsport.SendPacket([]byte("dialed"))
	srv := WrapConn(srvConn)
	got, err := srv.ReadPacket()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "dialed" {
		t.Fatalf("got %q want dialed", string(got))
	}
}

func TestNewTcpTransportDialErr(t *testing.T) {
	// 端口 1 上不太可能有监听，连接应立即失败
	if _, err := NewTcpTransport("127.0.0.1", "1"); err == nil {
		t.Fatal("expected dial error for closed port, got nil")
	}
}
