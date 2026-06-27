// Package integration 存放黑盒端到端/集成测试，仅依赖 gwk 的导出 API。
// 单元测试仍与各自被测包同目录存放（src/<pkg>/*_test.go）。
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
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// startEchoServer 启动一个本地 TCP echo 服务，返回端口与关闭函数。
func startEchoServer(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { ln.Close() }
}

// startGwkServer 启动真实的 gwkd 控制服务端（通过导出的 Serve 接口），返回服务端、控制端口与关闭函数。
func startGwkServer(t *testing.T) (*gwk.Server, int, func()) {
	t.Helper()
	srv := gwk.NewServer(&types.ServerOpts{
		LogLevel:   "error",
		ServerHost: "127.0.0.1",
		ServerPort: 0,
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("server listen: %v", err)
	}
	go srv.Serve(ln)
	return srv, ln.Addr().(*net.TCPAddr).Port, func() { ln.Close() }
}

// runClientErr 完成真实握手并建立 yamux 客户端会话，accept 到的流中继到本地 TCP 服务。
func runClientErr(ctrlPort int, tunopts *types.TunnelOpts) (string, func(), error) {
	tsport, err := transport.NewTcpTransport("127.0.0.1", strconv.Itoa(ctrlPort))
	if err != nil {
		return "", nil, err
	}
	if err := auth.HandleAuthReq(tsport, "test:test123"); err != nil {
		tsport.Close()
		return "", nil, err
	}
	msg, err := prepare.HandleTunnelReq(tsport, tunopts)
	if err != nil {
		tsport.Close()
		return "", nil, err
	}
	sess, err := session.Client(tsport.RawConn())
	if err != nil {
		tsport.Close()
		return "", nil, err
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
	return msg, func() { sess.Close(); tsport.Close() }, nil
}

func runClient(t *testing.T, ctrlPort int, tunopts *types.TunnelOpts) (string, func()) {
	t.Helper()
	msg, stop, err := runClientErr(ctrlPort, tunopts)
	if err != nil {
		t.Fatalf("runClient: %v", err)
	}
	return msg, stop
}

func remotePortFromMsg(t *testing.T, msg string) int {
	t.Helper()
	idx := strings.LastIndex(msg, ":")
	if idx < 0 {
		t.Fatalf("bad msg: %s", msg)
	}
	port, err := strconv.Atoi(msg[idx+1:])
	if err != nil {
		t.Fatalf("parse port from %q: %v", msg, err)
	}
	return port
}

// roundTrip 连接到 remote 端口，写入 payload 并读回等长的回显数据。
func roundTrip(t *testing.T, remotePort int, payload []byte) []byte {
	t.Helper()
	var conn net.Conn
	var err error
	for i := 0; i < 50; i++ {
		conn, err = net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", remotePort), time.Second)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial remote: %v", err)
	}
	defer conn.Close()

	go func() {
		conn.Write(payload)
	}()

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	return got
}

func TestTcpTunnelE2E(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runClient(t, ctrlPort, tunopts)
	defer stop()

	remotePort := remotePortFromMsg(t, msg)

	payload := []byte("hello gwk yamux integration")
	got := roundTrip(t, remotePort, payload)
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: got %q", string(got))
	}
}

func TestTcpTunnelLargePayload(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	payload := make([]byte, 1024*1024)
	rand.Read(payload)
	got := roundTrip(t, remotePort, payload)
	if !bytes.Equal(got, payload) {
		t.Fatalf("large echo mismatch: got %d bytes want %d", len(got), len(payload))
	}
}

func TestTcpTunnelConcurrent(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	const n = 20
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := []byte(fmt.Sprintf("conn-%d-payload-%d", id, id*7))
			got := roundTrip(t, remotePort, payload)
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("conn %d mismatch: got %q", id, string(got))
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

// TestTcpTunnelReconnectReusePort 验证稳定性：客户端掉线后服务端会清理并释放远端端口，
// 随后可在同一端口重新注册并恢复中继（模拟断线重连）。
func TestTcpTunnelReconnectReusePort(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runClient(t, ctrlPort, tunopts)
	remotePort := remotePortFromMsg(t, msg)

	payload := []byte("before-reconnect")
	if got := roundTrip(t, remotePort, payload); !bytes.Equal(got, payload) {
		t.Fatalf("pre-reconnect echo mismatch: %q", string(got))
	}

	stop() // 模拟客户端掉线

	deadline := time.Now().Add(5 * time.Second)
	var stop2 func()
	for {
		reopt := &types.TunnelOpts{Name: "tcp1b", Type: "tcp", LocalPort: echoPort, RemotePort: remotePort}
		_, s, err := runClientErr(ctrlPort, reopt)
		if err == nil {
			stop2 = s
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("could not re-register on freed port %d within deadline: %v", remotePort, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer stop2()

	payload2 := []byte("after-reconnect")
	if got := roundTrip(t, remotePort, payload2); !bytes.Equal(got, payload2) {
		t.Fatalf("post-reconnect echo mismatch: %q", string(got))
	}
}

func TestTcpTunnelRemotePortConflict(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("busy listen: %v", err)
	}
	defer busy.Close()
	busyPort := busy.Addr().(*net.TCPAddr).Port

	tsport, err := transport.NewTcpTransport("127.0.0.1", strconv.Itoa(ctrlPort))
	if err != nil {
		t.Fatalf("transport: %v", err)
	}
	defer tsport.Close()
	if err := auth.HandleAuthReq(tsport, "test:test123"); err != nil {
		t.Fatalf("auth: %v", err)
	}
	tunopts := &types.TunnelOpts{Name: "tcp1", Type: "tcp", LocalPort: echoPort, RemotePort: busyPort}
	if _, err := prepare.HandleTunnelReq(tsport, tunopts); err == nil {
		t.Fatal("expected error for busy remote port, got nil")
	}
}

func TestWebTunnelE2E(t *testing.T) {
	originLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("origin listen: %v", err)
	}
	defer originLn.Close()
	go http.Serve(originLn, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		io.WriteString(w, "hello-from-origin")
	}))
	originPort := originLn.Addr().(*net.TCPAddr).Port

	srv, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("http listen: %v", err)
	}
	defer httpLn.Close()
	go srv.ServeHTTP(httpLn)
	httpPort := httpLn.Addr().(*net.TCPAddr).Port

	tunopts := &types.TunnelOpts{Name: "web1", Type: "web", Subdomain: "demo", LocalPort: originPort}
	_, stop := runClient(t, ctrlPort, tunopts)
	defer stop()

	time.Sleep(100 * time.Millisecond)

	if body := webGet(t, httpPort, "demo.127.0.0.1"); !strings.Contains(body, "hello-from-origin") {
		t.Fatalf("unexpected response body: %q", body)
	}
}

func TestWebTunnelDuplicateSubdomain(t *testing.T) {
	echoPort, echoClose := startEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "web1", Type: "web", Subdomain: "dup", LocalPort: echoPort}
	_, stop := runClient(t, ctrlPort, tunopts)
	defer stop()
	time.Sleep(100 * time.Millisecond)

	tsport, err := transport.NewTcpTransport("127.0.0.1", strconv.Itoa(ctrlPort))
	if err != nil {
		t.Fatalf("transport: %v", err)
	}
	defer tsport.Close()
	if err := auth.HandleAuthReq(tsport, "test:test123"); err != nil {
		t.Fatalf("auth: %v", err)
	}
	dup := &types.TunnelOpts{Name: "web2", Type: "web", Subdomain: "dup", LocalPort: echoPort}
	if _, err := prepare.HandleTunnelReq(tsport, dup); err == nil {
		t.Fatal("expected duplicate subdomain error, got nil")
	}
}

// TestWebTunnelClientDisconnect 验证：web 客户端断开后，子域名被自动注销，
// 后续 HTTP 请求得到 "server host missing" 提示而非被路由。
func TestWebTunnelClientDisconnect(t *testing.T) {
	originLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("origin listen: %v", err)
	}
	defer originLn.Close()
	go http.Serve(originLn, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello-from-origin")
	}))
	originPort := originLn.Addr().(*net.TCPAddr).Port

	srv, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("http listen: %v", err)
	}
	defer httpLn.Close()
	go srv.ServeHTTP(httpLn)
	httpPort := httpLn.Addr().(*net.TCPAddr).Port

	tunopts := &types.TunnelOpts{Name: "web1", Type: "web", Subdomain: "gone", LocalPort: originPort}
	_, stop := runClient(t, ctrlPort, tunopts)
	time.Sleep(100 * time.Millisecond)

	if body := webGet(t, httpPort, "gone.127.0.0.1"); !strings.Contains(body, "hello-from-origin") {
		t.Fatalf("expected routed response before disconnect, got %q", body)
	}

	stop() // 客户端断开

	deadline := time.Now().Add(3 * time.Second)
	for {
		body := webGet(t, httpPort, "gone.127.0.0.1")
		if strings.Contains(body, "server host missing") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("subdomain not unregistered after client disconnect, body=%q", body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// webGet 通过 gwkd 的 http 入口端口发起一次带指定 Host 的 GET 请求，返回响应 body。
func webGet(t *testing.T, httpPort int, host string) string {
	t.Helper()
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Host = host
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
