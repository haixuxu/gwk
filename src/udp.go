package gwk

import (
	"fmt"
	"net"
	"sync"

	"github/xuxihai123/go-gwk/v1/src/transport"
	. "github/xuxihai123/go-gwk/v1/src/types"
)

// UDP 隧道数据面与 gwkjs 保持一致：在单条 yamux stream 上以 2 字节长度前缀分帧，
// 每个数据报前置 6 字节来源地址头（4 字节 IPv4 + 2 字节端口，大端）。
//
//	|<--len(2)-->|<--ip(4)-->|<--port(2)-->|<------ udp payload ------>|
//
// 2 字节长度前缀复用 transport 包的分帧实现（transport.WrapConn）。

const udpReadBufSize = 65535

// buildUDPAddr 将 UDP 地址编码为 6 字节地址头。
func buildUDPAddr(addr *net.UDPAddr) []byte {
	ip := addr.IP.To4()
	if ip == nil {
		ip = net.IPv4zero.To4()
	}
	return []byte{ip[0], ip[1], ip[2], ip[3], byte(addr.Port >> 8), byte(addr.Port & 0xff)}
}

// parseUDPAddr 从 6 字节地址头还原 UDP 地址。
func parseUDPAddr(buf []byte) *net.UDPAddr {
	return &net.UDPAddr{
		IP:   net.IPv4(buf[0], buf[1], buf[2], buf[3]),
		Port: int(buf[4])<<8 | int(buf[5]),
	}
}

// ---------------------------------------------------------------------------
// 服务端：在远端 UDP 端口收包 -> 经 yamux stream 转发给客户端 -> 回包写回来源
// ---------------------------------------------------------------------------

func (servss *Server) handleUdpTunnel(connobj *ConnectObj, tunopts *TunnelOpts) *StatusMsg {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: tunopts.RemotePort}
	udpConn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return &StatusMsg{Status: STATUS_FAILED, Message: err.Error()}
	}
	connobj.udpConn = udpConn
	localAddr := udpConn.LocalAddr().(*net.UDPAddr)
	// session 就绪后再开始读 UDP 包（与 tcp 隧道一致）
	connobj.activate = func() {
		go servss.handleUdpPipe(connobj)
	}
	msg := fmt.Sprintf("udp://%s:%d", servss.opts.ServerHost, localAddr.Port)
	return &StatusMsg{Status: STATUS_OK, Message: msg}
}

// handleUdpPipe 读取远端 UDP 端口的数据报，封上来源地址头后写入共享 stream。
func (servss *Server) handleUdpPipe(connobj *ConnectObj) {
	udpConn := connobj.udpConn
	buf := make([]byte, udpReadBufSize)
	for {
		n, raddr, err := udpConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		ts := servss.ensureUdpStream(connobj, udpConn)
		if ts == nil {
			continue
		}
		packet := append(buildUDPAddr(raddr), buf[:n]...)
		if err := ts.SendPacket(packet); err != nil {
			// 写失败则丢弃当前 stream，下一个包触发重建
			connobj.udpMu.Lock()
			if connobj.udpStream == ts {
				connobj.udpStream = nil
			}
			connobj.udpMu.Unlock()
		}
	}
}

// ensureUdpStream 懒创建唯一的 UDP 数据 stream，并启动回包读取协程。
func (servss *Server) ensureUdpStream(connobj *ConnectObj, udpConn *net.UDPConn) *transport.TcpTransport {
	connobj.udpMu.Lock()
	defer connobj.udpMu.Unlock()
	if connobj.udpStream != nil {
		return connobj.udpStream
	}
	raw, err := connobj.session.Open()
	if err != nil {
		servss.logger.Errorf("open udp stream err:%s\n", err.Error())
		return nil
	}
	ts := transport.WrapConn(raw)
	connobj.udpStream = ts
	go func() {
		for {
			packet, err := ts.ReadPacket()
			if err != nil {
				connobj.udpMu.Lock()
				if connobj.udpStream == ts {
					connobj.udpStream = nil
				}
				connobj.udpMu.Unlock()
				return
			}
			if len(packet) < 6 {
				continue
			}
			dst := parseUDPAddr(packet[:6])
			udpConn.WriteToUDP(packet[6:], dst)
		}
	}()
	return ts
}

// ---------------------------------------------------------------------------
// 客户端：从 stream 收 UDP 包 -> 转发本地 UDP 服务 -> 回包封地址头写回 stream
// ---------------------------------------------------------------------------

func (cli *Client) handleUdpStream(tunopts *TunnelOpts, stream net.Conn, sucessMsg string) {
	defer stream.Close()
	cli.updateConsole(tunopts, fmt.Sprintf("%s \033[32m<->\033[0m", sucessMsg))
	localAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: tunopts.LocalPort}
	ForwardUDPStreamToLocal(stream, localAddr)
	cli.updateConsole(tunopts, sucessMsg)
}

// ForwardUDPStreamToLocal 从 yamux stream 读取（带 6 字节来源地址头的）UDP 数据报，
// 按来源转发到本地 UDP 服务，并把本地回包封上同一地址头写回 stream。
// stream 关闭或出错时返回，期间为每个来源维护一个本地 UDP socket。
func ForwardUDPStreamToLocal(stream net.Conn, localAddr *net.UDPAddr) {
	ts := transport.WrapConn(stream)

	var mu sync.Mutex
	clients := make(map[string]*net.UDPConn)
	defer func() {
		mu.Lock()
		for _, c := range clients {
			c.Close()
		}
		mu.Unlock()
	}()

	// 串行化写回，避免多来源的回包帧在 stream 上交错
	var sendMu sync.Mutex
	send := func(b []byte) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return ts.SendPacket(b)
	}

	for {
		packet, err := ts.ReadPacket()
		if err != nil {
			return
		}
		if len(packet) < 6 {
			continue
		}
		addrbuf := append([]byte{}, packet[:6]...)
		payload := packet[6:]
		key := string(addrbuf)

		mu.Lock()
		lc, ok := clients[key]
		if !ok {
			conn, derr := net.DialUDP("udp", nil, localAddr)
			if derr != nil {
				mu.Unlock()
				continue
			}
			clients[key] = conn
			lc = conn
			// 本地服务回包 -> 封同一来源地址头 -> 写回 stream
			go func(c *net.UDPConn, hdr []byte) {
				rbuf := make([]byte, udpReadBufSize)
				for {
					rn, rerr := c.Read(rbuf)
					if rerr != nil {
						return
					}
					out := append(append([]byte{}, hdr...), rbuf[:rn]...)
					if serr := send(out); serr != nil {
						return
					}
				}
			}(conn, addrbuf)
		}
		mu.Unlock()
		lc.Write(payload)
	}
}
