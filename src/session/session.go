package session

import (
	"io"
	"net"
	"time"

	"github.com/hashicorp/yamux"
)

// buildConfig 返回 gwk 使用的 yamux 配置。
// 启用内置 KeepAlive 替代原来的手动 Ping/Pong 心跳，并丢弃 yamux 日志以免干扰客户端 TUI。
func buildConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 5 * time.Second
	cfg.ConnectionWriteTimeout = 10 * time.Second
	cfg.LogOutput = io.Discard
	return cfg
}

// Server 在握手完成后的 raw conn 上创建服务端 yamux 会话。
func Server(conn net.Conn) (*yamux.Session, error) {
	return yamux.Server(conn, buildConfig())
}

// Client 在握手完成后的 raw conn 上创建客户端 yamux 会话。
func Client(conn net.Conn) (*yamux.Session, error) {
	return yamux.Client(conn, buildConfig())
}
