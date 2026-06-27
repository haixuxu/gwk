package integration

import (
	"bytes"
	"crypto/rand"
	"fmt"
	gwk "github/xuxihai123/go-gwk/v1/src"
	"github/xuxihai123/go-gwk/v1/src/auth"
	"github/xuxihai123/go-gwk/v1/src/prepare"
	"github/xuxihai123/go-gwk/v1/src/session"
	"github/xuxihai123/go-gwk/v1/src/transport"
	"github/xuxihai123/go-gwk/v1/src/types"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"
)

// startUdpEchoServer 启动一个本地 UDP echo 服务，原样回显收到的数据报。
func startUdpEchoServer(t *testing.T) (int, func()) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("udp echo listen: %v", err)
	}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, raddr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			conn.WriteToUDP(buf[:n], raddr)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port, func() { conn.Close() }
}

// runUdpClient 完成握手、建立 yamux 客户端会话，并用导出的 ForwardUDPStreamToLocal 中继到本地 UDP 服务。
func runUdpClient(t *testing.T, ctrlPort int, tunopts *types.TunnelOpts) (string, func()) {
	t.Helper()
	tsport, err := transport.NewTcpTransport("127.0.0.1", strconv.Itoa(ctrlPort))
	if err != nil {
		t.Fatalf("client transport: %v", err)
	}
	if err := auth.HandleAuthReq(tsport, "test:test123"); err != nil {
		t.Fatalf("client auth: %v", err)
	}
	msg, err := prepare.HandleTunnelReq(tsport, tunopts)
	if err != nil {
		t.Fatalf("client tunnel req: %v", err)
	}
	sess, err := session.Client(tsport.RawConn())
	if err != nil {
		t.Fatalf("client session: %v", err)
	}
	localAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: tunopts.LocalPort}
	go func() {
		for {
			stream, err := sess.Accept()
			if err != nil {
				return
			}
			go gwk.ForwardUDPStreamToLocal(stream, localAddr)
		}
	}()
	return msg, func() { sess.Close(); tsport.Close() }
}

// udpRoundTrip 向 remote UDP 端口发送 payload，周期性重发以兼容流懒创建/丢包，返回首个收到的回显数据报。
func udpRoundTrip(t *testing.T, remotePort int, payload []byte) []byte {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: remotePort})
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer conn.Close()

	buf := make([]byte, 65535)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("udp write: %v", err)
		}
		conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, err := conn.Read(buf)
		if err == nil {
			return append([]byte{}, buf[:n]...)
		}
	}
	t.Fatalf("no udp echo within deadline")
	return nil
}

// udpExpect 在 conn 上发送 payload 并等待与之完全相等的回显，忽略可能的重发/迟到的杂散数据报。
func udpExpect(conn *net.UDPConn, payload []byte) bool {
	buf := make([]byte, 65535)
	deadline := time.Now().Add(3 * time.Second)
	conn.Write(payload)
	for time.Now().Before(deadline) {
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			conn.Write(payload)
			continue
		}
		if bytes.Equal(buf[:n], payload) {
			return true
		}
	}
	return false
}

func TestUdpTunnelE2E(t *testing.T) {
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runUdpClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	payload := []byte("hello gwk udp tunnel")
	got := udpRoundTrip(t, remotePort, payload)
	if !bytes.Equal(got, payload) {
		t.Fatalf("udp echo mismatch: got %q want %q", string(got), string(payload))
	}
}

func TestUdpTunnelLargePayload(t *testing.T) {
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runUdpClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	payload := make([]byte, 60000)
	rand.Read(payload)
	got := udpRoundTrip(t, remotePort, payload)
	if !bytes.Equal(got, payload) {
		t.Fatalf("large udp echo mismatch: got %d bytes want %d", len(got), len(payload))
	}
}

// TestUdpTunnelMultiClient 验证多个来源（不同源端口）的 UDP 客户端在共享 stream 上互不串流。
func TestUdpTunnelMultiClient(t *testing.T) {
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runUdpClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	const n = 10
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := []byte(fmt.Sprintf("client-%d-data-%d", id, id*13))
			got := udpRoundTrip(t, remotePort, payload)
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("client %d mismatch: got %q want %q", id, string(got), string(payload))
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

// TestUdpTunnelRemotePortConflict 验证注册已被占用的 UDP 远端端口时返回错误。
func TestUdpTunnelRemotePortConflict(t *testing.T) {
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	busy, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("busy udp listen: %v", err)
	}
	defer busy.Close()
	busyPort := busy.LocalAddr().(*net.UDPAddr).Port

	tsport, err := transport.NewTcpTransport("127.0.0.1", strconv.Itoa(ctrlPort))
	if err != nil {
		t.Fatalf("transport: %v", err)
	}
	defer tsport.Close()
	if err := auth.HandleAuthReq(tsport, "test:test123"); err != nil {
		t.Fatalf("auth: %v", err)
	}
	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: busyPort}
	if _, err := prepare.HandleTunnelReq(tsport, tunopts); err == nil {
		t.Fatal("expected error for busy udp remote port, got nil")
	}
}

// TestUdpTunnelSustained 验证单个客户端在共享 stream 上连续收发多个数据报，全部正确回显。
func TestUdpTunnelSustained(t *testing.T) {
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runUdpClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: remotePort})
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer conn.Close()

	const packets = 100
	for i := 0; i < packets; i++ {
		payload := []byte(fmt.Sprintf("seq-%05d-payload", i))
		if !udpExpect(conn, payload) {
			t.Fatalf("packet %d not echoed within deadline", i)
		}
	}
}

// TestUdpTunnelConcurrentStress 用高并发充当压力测试，反复冲击共享 stream、发送串行锁与来源映射表。
func TestUdpTunnelConcurrentStress(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping udp stress test in short mode")
	}
	echoPort, echoClose := startUdpEchoServer(t)
	defer echoClose()
	_, ctrlPort, srvClose := startGwkServer(t)
	defer srvClose()

	tunopts := &types.TunnelOpts{Name: "udp1", Type: "udp", LocalPort: echoPort, RemotePort: 0}
	msg, stop := runUdpClient(t, ctrlPort, tunopts)
	defer stop()
	remotePort := remotePortFromMsg(t, msg)

	const clients = 40
	const perClient = 10
	var wg sync.WaitGroup
	errCh := make(chan error, clients)
	for c := 0; c < clients; c++ {
		wg.Add(1)
		go func(cid int) {
			defer wg.Done()
			conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: remotePort})
			if err != nil {
				errCh <- fmt.Errorf("client %d dial: %v", cid, err)
				return
			}
			defer conn.Close()
			for i := 0; i < perClient; i++ {
				payload := []byte(fmt.Sprintf("c%03d-pkt%03d-%d", cid, i, cid*7+i))
				if !udpExpect(conn, payload) {
					errCh <- fmt.Errorf("client %d packet %d not echoed", cid, i)
					return
				}
			}
		}(c)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}
