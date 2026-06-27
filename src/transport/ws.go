package transport

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsConn 把 gorilla websocket 连接适配成 net.Conn，使握手分帧与 yamux 会话
// 都能直接跑在 websocket 之上（每次 Write 对应一条二进制消息，Read 跨消息拼接字节流）。
type wsConn struct {
	ws     *websocket.Conn
	reader io.Reader // 当前正在消费的消息体
	rmu    sync.Mutex
	wmu    sync.Mutex
}

func newWsConn(ws *websocket.Conn) *wsConn {
	return &wsConn{ws: ws}
}

func (c *wsConn) Read(b []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	for {
		if c.reader == nil {
			mt, r, err := c.ws.NextReader()
			if err != nil {
				return 0, err
			}
			if mt != websocket.BinaryMessage && mt != websocket.TextMessage {
				continue
			}
			c.reader = r
		}
		n, err := c.reader.Read(b)
		if err == io.EOF {
			// 当前消息读尽，转读下一条消息
			c.reader = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *wsConn) Write(b []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (c *wsConn) Close() error { return c.ws.Close() }

func (c *wsConn) LocalAddr() net.Addr  { return c.ws.LocalAddr() }
func (c *wsConn) RemoteAddr() net.Addr { return c.ws.RemoteAddr() }

func (c *wsConn) SetDeadline(t time.Time) error {
	if err := c.ws.SetReadDeadline(t); err != nil {
		return err
	}
	return c.ws.SetWriteDeadline(t)
}

func (c *wsConn) SetReadDeadline(t time.Time) error  { return c.ws.SetReadDeadline(t) }
func (c *wsConn) SetWriteDeadline(t time.Time) error { return c.ws.SetWriteDeadline(t) }

// WsDialOpts 控制 websocket 拨号行为。
type WsDialOpts struct {
	// SkipVerify 跳过 TLS 证书校验（自签证书或调试场景）。
	SkipVerify bool
	// Host 覆盖 Host 头（经 Nginx 等做按域名分流时使用）；为空则取 URL 中的 host。
	Host string
}

// NewWsTransport 通过 websocket 连接到 rawURL（形如 ws://host:port/path 或 wss://host/path），
// 返回的 TcpTransport 与裸 TCP 版本接口一致：握手用 2 字节分帧，完成后 RawConn() 交给 yamux。
func NewWsTransport(rawURL string, opts WsDialOpts) (*TcpTransport, error) {
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	if opts.SkipVerify {
		dialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	var header http.Header
	if opts.Host != "" {
		header = http.Header{"Host": []string{opts.Host}}
	}

	ws, _, err := dialer.Dial(rawURL, header)
	if err != nil {
		return nil, err
	}
	return &TcpTransport{conn: newWsConn(ws)}, nil
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// 隧道控制连接不做同源校验，由上层 token 鉴权与 TLS（通常由前置 Nginx 终止）保证安全。
	CheckOrigin: func(r *http.Request) bool { return true },
}

// AcceptWs 把进入的 HTTP 请求升级为 websocket，并包装成 TcpTransport。
func AcceptWs(w http.ResponseWriter, r *http.Request) (*TcpTransport, error) {
	ws, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, err
	}
	return &TcpTransport{conn: newWsConn(ws)}, nil
}
