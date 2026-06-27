package relay

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestRelayBidirectional(t *testing.T) {
	la, lb := net.Pipe()
	ra, rb := net.Pipe()
	defer la.Close()
	defer ra.Close()

	go Relay(lb, rb)

	// la -> ra
	go la.Write([]byte("ping"))
	buf := make([]byte, 4)
	if _, err := io.ReadFull(ra, buf); err != nil {
		t.Fatalf("read ra: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("got %q want ping", string(buf))
	}

	// ra -> la
	go ra.Write([]byte("pong"))
	if _, err := io.ReadFull(la, buf); err != nil {
		t.Fatalf("read la: %v", err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q want pong", string(buf))
	}
}

func TestRelayCloseOnEOF(t *testing.T) {
	la, lb := net.Pipe()
	ra, rb := net.Pipe()
	defer ra.Close()

	done := make(chan struct{})
	go func() {
		Relay(lb, rb)
		close(done)
	}()

	// 关闭一端后，Relay 应解除阻塞返回
	la.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Relay did not return after one side closed")
	}
}
