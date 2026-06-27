package gwk

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"github/xuxihai123/go-gwk/v1/src/auth"
	"github/xuxihai123/go-gwk/v1/src/prepare"
	"github/xuxihai123/go-gwk/v1/src/relay"
	"github/xuxihai123/go-gwk/v1/src/session"
	"github/xuxihai123/go-gwk/v1/src/transport"
	. "github/xuxihai123/go-gwk/v1/src/types"
	"github/xuxihai123/go-gwk/v1/src/utils"
	"log"
	"net"
	"net/http"
	"regexp"
	"sync"

	"github.com/bbk47/toolbox"
	"github.com/hashicorp/yamux"
)

type ConnectObj struct {
	uid     string
	session *yamux.Session
	tunopts *TunnelOpts
	url     string
	ln      net.Listener
	// udp 隧道相关：远端 UDP 监听 + 唯一的数据 stream（懒创建，受 udpMu 保护）
	udpConn   *net.UDPConn
	udpStream *transport.TcpTransport
	udpMu     sync.Mutex
	// activate 在 yamux session 建立后才执行，避免外部连接早于 session 就绪导致空指针
	activate func()
}

type Server struct {
	opts        *ServerOpts
	logger      *toolbox.Logger
	connections map[string]*ConnectObj
	webTunnels  map[string]*ConnectObj //线程共享变量
	rlock       sync.Mutex
}

func NewServer(opt *ServerOpts) *Server {
	s := &Server{}
	s.opts = opt
	s.webTunnels = make(map[string]*ConnectObj)
	s.connections = make(map[string]*ConnectObj)
	s.logger = utils.NewLogger("S", opt.LogLevel)
	return s
}

func (servss *Server) handleTcpPipe(connobj *ConnectObj, listener net.Listener, addr *net.TCPAddr) {
	defer listener.Close()
	// 处理新连接
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()

			newstream, err := connobj.session.Open()
			if err != nil {
				servss.logger.Infof("create stream err:%s\n", err.Error())
				return
			}
			defer newstream.Close()
			servss.logger.Infof("create stream ok:%s\n", addr.String())
			err = relay.Relay(conn, newstream)
			if err != nil {
				servss.logger.Errorf("stream err:%s\n", err.Error())
			} else {
				servss.logger.Infof("stream close:%s\n", addr.String())

			}
		}()
	}
}

func (servss *Server) handleTcpTunnel(connobj *ConnectObj, tunopts *TunnelOpts) *StatusMsg {
	//servss.logger.Infof("handle tcp stub===>", tunopts)
	remoteAddr := fmt.Sprintf("%s:%d", "127.0.0.1", tunopts.RemotePort)
	listener, err := net.Listen("tcp", remoteAddr)
	if err != nil {
		return &StatusMsg{Status: STATUS_FAILED, Message: err.Error()}
	}

	// 获取监听的地址和端口号
	addr := listener.Addr().(*net.TCPAddr)
	connobj.ln = listener
	connobj.activate = func() {
		go servss.handleTcpPipe(connobj, listener, addr)
	}

	msg := fmt.Sprintf("tcp://%s:%d", servss.opts.ServerHost, addr.Port)
	return &StatusMsg{Status: STATUS_OK, Message: msg}
}

func (servss *Server) handleWebTunnel(connobj *ConnectObj, tunopts *TunnelOpts) *StatusMsg {
	//servss.logger.Infof("handle web stub===>", tunopts)
	fulldomain := fmt.Sprintf("%s.%s", tunopts.Subdomain, servss.opts.ServerHost)

	servss.rlock.Lock()
	if servss.webTunnels[fulldomain] != nil {
		servss.rlock.Unlock()
		return &StatusMsg{Status: STATUS_FAILED, Message: "subdomain existed!"}
	}
	connobj.url = "http://" + fulldomain
	servss.webTunnels[fulldomain] = connobj
	servss.rlock.Unlock()

	url := fmt.Sprintf("http://%s:%d", fulldomain, servss.opts.HttpAddr)
	return &StatusMsg{Status: STATUS_OK, Message: url}
}

func (servss *Server) expectedToken() string {
	if servss.opts.Token != "" {
		return servss.opts.Token
	}
	return DefaultToken
}

// handleConnection 处理裸 TCP 控制连接（也用于内部测试）。
func (servss *Server) handleConnection(conn net.Conn) {
	servss.handleTransport(transport.WrapConn(conn))
}

// handleTransport 在已建立的传输（裸 TCP 或 websocket）上完成鉴权、隧道协商与 yamux 会话。
func (servss *Server) handleTransport(tsport *transport.TcpTransport) {
	defer tsport.Close()

	expected := servss.expectedToken()
	err := auth.HandleAuthRes(tsport, func(authstr string) *StatusMsg {
		servss.logger.Infof("hand auth===>%s\n", authstr)
		if authstr == expected {
			return &StatusMsg{Status: STATUS_OK, Message: "success"}
		} else {
			return &StatusMsg{Status: STATUS_FAILED, Message: "user/pass error!"}
		}
	})

	if err != nil {
		return
	}
	connobj := &ConnectObj{uid: utils.GetUUID()}

	tunnelReady := false
	err = prepare.HandleTunnelRes(tsport, func(tunopts *TunnelOpts) *StatusMsg {
		tunopsstr, _ := json.Marshal(tunopts)
		servss.logger.Infof("tunopts:%s\n", string(tunopsstr))
		connobj.tunopts = tunopts
		var statusMsg *StatusMsg
		if tunopts.Type == "tcp" {
			statusMsg = servss.handleTcpTunnel(connobj, tunopts)
		} else if tunopts.Type == "udp" {
			statusMsg = servss.handleUdpTunnel(connobj, tunopts)
		} else {
			statusMsg = servss.handleWebTunnel(connobj, tunopts)
		}
		tunnelReady = statusMsg.Status == STATUS_OK
		return statusMsg
	})

	if err != nil {
		return
	}
	// tunnel 注册失败（端口占用/子域名冲突），不再建立 yamux 会话
	if !tunnelReady {
		if connobj.ln != nil {
			connobj.ln.Close()
		}
		if connobj.udpConn != nil {
			connobj.udpConn.Close()
		}
		return
	}

	sess, err := session.Server(tsport.RawConn())
	if err != nil {
		servss.logger.Errorf("create yamux session err:%s\n", err.Error())
		return
	}
	servss.rlock.Lock()
	connobj.session = sess
	servss.connections[connobj.uid] = connobj
	servss.rlock.Unlock()

	// session 就绪后再启动监听端口的 accept 循环
	if connobj.activate != nil {
		connobj.activate()
	}

	// yamux 内置 KeepAlive，会话关闭时 CloseChan 解除阻塞
	<-sess.CloseChan()
	//fmt.Println("clear =====>")
	// clear
	servss.rlock.Lock()
	defer servss.rlock.Unlock()
	delete(servss.connections, connobj.uid)

	if connobj.tunopts == nil {
		return
	}
	tunopts := connobj.tunopts
	if tunopts.Type == "web" && len(connobj.url) > 7 {
		fulldomain := connobj.url[7:]
		servss.logger.Infof("remove web fulldomain:%s\n", fulldomain)
		delete(servss.webTunnels, fulldomain)
	}

	if connobj.ln != nil {
		servss.logger.Infof("stop server on 127.0.0.1:%d\n", tunopts.RemotePort)
		_ = connobj.ln.Close()
	}

	if connobj.udpConn != nil {
		servss.logger.Infof("stop udp server on 127.0.0.1:%d\n", tunopts.RemotePort)
		_ = connobj.udpConn.Close()
	}
}

func (servss *Server) handleHttpRequest(conn net.Conn) {
	defer conn.Close()

	req, err := utils.ParseHttpHeader(conn)
	if err != nil {
		conn.Write([]byte("HTTP/1.1 200 OK\n\n invalid http request\r\n"))
		return
	}

	// 获取请求头部的 Host
	host := req.Headers["Host"]
	re := regexp.MustCompile(`:\d+`)
	targetDomain := re.ReplaceAllString(host, "")

	servss.rlock.Lock()
	connobj := servss.webTunnels[targetDomain]
	var sess *yamux.Session
	if connobj != nil {
		sess = connobj.session
	}
	servss.rlock.Unlock()

	if connobj == nil || sess == nil {
		conn.Write([]byte("HTTP/1.1 200 OK\n\n server host missing!\r\n"))
		return
	}
	newstream, err := sess.Open()
	if err != nil {
		conn.Write([]byte(fmt.Sprintf("HTTP/1.1 200 OK\n\n%s\r\n", err.Error())))
		return
	}
	defer newstream.Close()
	servss.logger.Infof("create stream ok..for %s\n", host)
	newstream.Write(req.RawBuffer)
	newstream.Write([]byte("\r\n"))
	err = relay.Relay(conn, newstream)
	if err != nil {
		servss.logger.Errorf("stream err:%s\n", err.Error())
	} else {
		servss.logger.Infof("stream close:%s\n", host)
	}
}

// Serve 在 ln 上接受控制连接（auth/tunnel 握手 + yamux 会话），直到 ln 被关闭。
func (servss *Server) Serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go servss.handleConnection(conn)
	}
}

// ServeHTTP 在 ln 上接受外部 HTTP 入口请求并按子域名路由到对应 web tunnel，直到 ln 被关闭。
func (servss *Server) ServeHTTP(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go servss.handleHttpRequest(conn)
	}
}

func (servss *Server) initTcpServer(wg *sync.WaitGroup) {
	defer wg.Done()
	opts := servss.opts

	address := fmt.Sprintf("%s:%d", "127.0.0.1", opts.ServerPort)
	tcpserver, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatal(err)
	}

	servss.logger.Infof("server listen on tcp://127.0.0.1:%d\n", opts.ServerPort)
	servss.Serve(tcpserver)
}

func (servss *Server) initHttpsServer(wg *sync.WaitGroup) {
	defer wg.Done()
	listenPort := servss.opts.HttpsAddr
	address := fmt.Sprintf("%s:%d", "127.0.0.1", listenPort)
	cer, err := tls.LoadX509KeyPair(servss.opts.TlsCrt, servss.opts.TlsKey)
	if err != nil {
		log.Fatal(err)
	}
	config := &tls.Config{Certificates: []tls.Certificate{cer}}
	ln, err := tls.Listen("tcp", address, config)
	if err != nil {
		log.Fatal(err)
	}
	servss.logger.Infof("https server listen on %s\n", address)
	servss.ServeHTTP(ln)
}

// ServeWs 在 ln 上以 websocket 作为控制/隧道通道：把配置 Path 上的请求升级为 websocket
// 再交给握手 + yamux 会话处理，直到 ln 被关闭。
func (servss *Server) ServeWs(ln net.Listener) {
	path := servss.opts.Path
	if path == "" {
		path = DefaultWsPath
	}

	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		tsport, err := transport.AcceptWs(w, r)
		if err != nil {
			servss.logger.Errorf("ws upgrade err:%s\n", err.Error())
			return
		}
		servss.handleTransport(tsport)
	})

	_ = (&http.Server{Handler: mux}).Serve(ln)
}

// initWsServer 在 ServerPort 上监听并以 websocket 承载控制/隧道通道。
// 通常前置 Nginx 在 443 终止 TLS 并按路径反代到此端口，实现 WSS 伪装、无需新开公网入站口。
func (servss *Server) initWsServer(wg *sync.WaitGroup) {
	defer wg.Done()
	opts := servss.opts

	path := opts.Path
	if path == "" {
		path = DefaultWsPath
	}

	address := fmt.Sprintf("%s:%d", "127.0.0.1", opts.ServerPort)
	ln, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatal(err)
	}
	servss.logger.Infof("server listen on ws://127.0.0.1:%d%s\n", opts.ServerPort, path)
	servss.ServeWs(ln)
}

func (servss *Server) initHttpServer(wg *sync.WaitGroup) {
	defer wg.Done()
	listenPort := servss.opts.HttpAddr
	address := fmt.Sprintf("%s:%d", "127.0.0.1", listenPort)
	ln, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatal(err)
	}
	servss.logger.Infof("http server listen on %s\n", address)
	servss.ServeHTTP(ln)
}
func (servss *Server) Bootstrap() {
	opts := servss.opts
	var wg sync.WaitGroup

	wg.Add(1)
	if opts.Transport == "ws" {
		go servss.initWsServer(&wg)
	} else {
		go servss.initTcpServer(&wg)
	}

	if opts.HttpAddr != 0 {
		wg.Add(1)
		go servss.initHttpServer(&wg)
	}

	if opts.HttpsAddr != 0 {
		wg.Add(1)
		go servss.initHttpsServer(&wg)
	}

	wg.Wait()
	println("all goroutine finished!")
}
