package session

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// newSessionPair 在 loopback TCP 上建立一对 server/client yamux 会话。
func newSessionPair(t *testing.T) (*yamux.Session, *yamux.Session) {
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
	cconn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	sconn := <-ch

	srv, err := Server(sconn)
	if err != nil {
		t.Fatalf("server session: %v", err)
	}
	cli, err := Client(cconn)
	if err != nil {
		t.Fatalf("client session: %v", err)
	}
	return srv, cli
}

func TestYamuxSessionCreate(t *testing.T) {
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()
	if srv.IsClosed() || cli.IsClosed() {
		t.Fatal("sessions should be open")
	}
}

func TestYamuxOpenAccept(t *testing.T) {
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()

	go func() {
		s, _ := srv.Open()
		s.Write([]byte("hello"))
		s.Close()
	}()

	stream, err := cli.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer stream.Close()
	buf, _ := io.ReadAll(stream)
	if string(buf) != "hello" {
		t.Fatalf("got %q", string(buf))
	}
}

func transferTest(t *testing.T, size int) {
	t.Helper()
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()

	payload := make([]byte, size)
	rand.Read(payload)

	go func() {
		s, err := srv.Open()
		if err != nil {
			return
		}
		s.Write(payload)
		s.Close()
	}()

	stream, err := cli.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer stream.Close()
	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("size %d: got %d bytes mismatch", size, len(got))
	}
}

func TestYamuxSingleStreamSmall(t *testing.T) { transferTest(t, 1024) }
func TestYamuxSingleStreamLarge(t *testing.T) { transferTest(t, 1024*1024) }

func concurrentStreams(t *testing.T, count, size int) {
	t.Helper()
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()

	payload := make([]byte, size)
	rand.Read(payload)

	// 服务端开 count 个流，各写一份 payload
	go func() {
		var wg sync.WaitGroup
		for i := 0; i < count; i++ {
			s, err := srv.Open()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(st net.Conn) {
				defer wg.Done()
				st.Write(payload)
				st.Close()
			}(s)
		}
		wg.Wait()
	}()

	var wg sync.WaitGroup
	errCh := make(chan error, count)
	for i := 0; i < count; i++ {
		stream, err := cli.Accept()
		if err != nil {
			t.Fatalf("accept %d: %v", i, err)
		}
		wg.Add(1)
		go func(st net.Conn) {
			defer wg.Done()
			defer st.Close()
			got, err := io.ReadAll(st)
			if err != nil {
				errCh <- err
				return
			}
			if !bytes.Equal(got, payload) {
				errCh <- io.ErrUnexpectedEOF
			}
		}(stream)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("stream data mismatch: %v", err)
	}
}

func TestYamuxConcurrentStreams10(t *testing.T)  { concurrentStreams(t, 10, 100*1024) }
func TestYamuxConcurrentStreams100(t *testing.T) { concurrentStreams(t, 100, 10*1024) }

func TestYamuxStreamClose(t *testing.T) {
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()

	go func() {
		s, _ := srv.Open()
		s.Write([]byte("abc"))
		s.Close()
	}()

	stream, err := cli.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer stream.Close()
	buf := make([]byte, 3)
	if _, err := io.ReadFull(stream, buf); err != nil {
		t.Fatalf("readfull: %v", err)
	}
	// 对端 Close 后应读到 EOF
	if _, err := stream.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestYamuxSessionCloseChan(t *testing.T) {
	srv, cli := newSessionPair(t)
	defer cli.Close()

	go func() {
		time.Sleep(20 * time.Millisecond)
		srv.Close()
	}()

	select {
	case <-srv.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("CloseChan did not fire after Close")
	}
}

// TestYamuxKeepalive 验证空闲连接在超过 KeepAliveInterval(5s) 后仍存活，
// 且随后仍能正常开流传输数据（内置心跳生效）。
func TestYamuxKeepalive(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping keepalive timing test in short mode")
	}
	srv, cli := newSessionPair(t)
	defer srv.Close()
	defer cli.Close()

	// 空闲等待超过 KeepAliveInterval，期间无任何业务数据
	time.Sleep(7 * time.Second)

	if srv.IsClosed() || cli.IsClosed() {
		t.Fatal("session closed while idle; keepalive did not keep it alive")
	}

	go func() {
		s, err := srv.Open()
		if err != nil {
			return
		}
		s.Write([]byte("alive"))
		s.Close()
	}()

	stream, err := cli.Accept()
	if err != nil {
		t.Fatalf("accept after idle: %v", err)
	}
	defer stream.Close()
	buf, _ := io.ReadAll(stream)
	if string(buf) != "alive" {
		t.Fatalf("got %q after idle period", string(buf))
	}
}

func TestYamuxDeadConnDetect(t *testing.T) {
	srv, cli := newSessionPair(t)
	defer srv.Close()

	// 强制关闭客户端底层会话，服务端 Accept 应返回 error
	cli.Close()

	if _, err := srv.Accept(); err == nil {
		t.Fatal("expected accept error after peer session closed")
	}
}
