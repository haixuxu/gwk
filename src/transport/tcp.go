package transport

import (
	"fmt"
	"io"
	"net"
	"time"
)

func SendStreamSocket(socket net.Conn, data []byte) (err error) {
	length := len(data)
	data2 := append([]byte{uint8(length >> 8), uint8(length % 256)}, data...)
	_, err = socket.Write(data2)
	return err
}

type TcpTransport struct {
	conn net.Conn
}

func (ts *TcpTransport) SendPacket(data []byte) (err error) {
	return SendStreamSocket(ts.conn, data)
}

func (wst *TcpTransport) Close() (err error) {
	return wst.conn.Close()
}

func (ts *TcpTransport) ReadPacket() ([]byte, error) {
	// 接收数据：必须读满全部字节，避免 TCP 分片导致解帧错乱
	lenbuf := make([]byte, 2)
	_, err := io.ReadFull(ts.conn, lenbuf)
	if err != nil {
		return nil, err
	}
	leng := int(lenbuf[0])*256 + int(lenbuf[1])
	databuf := make([]byte, leng)
	_, err = io.ReadFull(ts.conn, databuf)
	if err != nil {
		return nil, err
	}
	return databuf, nil
}

// RawConn 返回底层 net.Conn，握手完成后交给 yamux 接管。
func (ts *TcpTransport) RawConn() net.Conn {
	return ts.conn
}

func NewTcpTransport(host, port string) (transport *TcpTransport, err error) {
	remoteAddr := fmt.Sprintf("%s:%s", host, port)

	tSocket, err := net.DialTimeout("tcp", remoteAddr, time.Second*10)
	if err != nil {
		return nil, err
	}

	ts := &TcpTransport{conn: tSocket}
	return ts, nil
}

func WrapConn(conn net.Conn) *TcpTransport {
	ts := &TcpTransport{conn: conn}
	return ts
}
