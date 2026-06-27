package gwk

import (
	"fmt"
	"github.com/bbk47/toolbox"
	"github/xuxihai123/go-gwk/v1/src/auth"
	"github/xuxihai123/go-gwk/v1/src/console"
	"github/xuxihai123/go-gwk/v1/src/prepare"
	"github/xuxihai123/go-gwk/v1/src/relay"
	"github/xuxihai123/go-gwk/v1/src/session"
	"github/xuxihai123/go-gwk/v1/src/transport"
	. "github/xuxihai123/go-gwk/v1/src/types"
	"github/xuxihai123/go-gwk/v1/src/utils"
	"net"
	"strconv"
	"sync"
	"time"
)

type Client struct {
	pr     *console.Printer
	opts   *ClientOpts
	logger *toolbox.Logger
	// inner attr
	tunnelStatus uint8
}

type ConsoleMsg struct {
	name       string
	statusText string
}

func NewClient(opts *ClientOpts) Client {
	cli := Client{}

	cli.opts = opts
	cli.pr = console.NewPrinter()
	cli.logger = utils.NewLogger("C", opts.LogLevel)

	return cli
}

func (cli *Client) handleStream(tunopts *TunnelOpts, stream net.Conn, sucessMsg string) {
	defer stream.Close()

	targetAddr := fmt.Sprintf("%s:%d", "127.0.0.1", tunopts.LocalPort)
	//cli.logger.Infof("REQ CONNECT=>%s\n", targetAddr)
	cli.updateConsole(tunopts, fmt.Sprintf("%s \033[32m->\033[0m", sucessMsg))
	tsocket, err := net.DialTimeout("tcp", targetAddr, 5*time.Second)
	if err != nil {
		cli.updateConsole(tunopts, fmt.Sprintf("%s \033[31mx\033[0m", sucessMsg))
		return
	}
	defer tsocket.Close()
	cli.updateConsole(tunopts, fmt.Sprintf("%s \033[32m<->\033[0m", sucessMsg))
	//cli.logger.Infof("DIAL SUCCESS==>%s\n", targetAddr)
	err = relay.Relay(tsocket, stream)
	if err != nil {
		cli.updateConsole(tunopts, fmt.Sprintf("%s stream err:\033[31m%s\033[0m", sucessMsg, err.Error()))
		//cli.logger.Errorf("stream err:%s\n", err.Error())
	} else {
		cli.updateConsole(tunopts, sucessMsg)
		//cli.logger.Infof("stream close====>", stream.Cid)
	}
}

func (cli *Client) updateConsole(tunopts *TunnelOpts, statusText string) {
	tunopts.Status = statusText
	msg := "stub list:\n"
	for _, value := range cli.opts.Tunnels {
		msg = fmt.Sprintf("%s%-10s%s\n", msg, value.Name, value.Status)
	}
	cli.pr.Flush(msg)
}

func (cli *Client) token() string {
	if cli.opts.Token != "" {
		return cli.opts.Token
	}
	return DefaultToken
}

// dialTransport 按配置的 transport 建立到服务端的控制/隧道连接：
// "ws"/"wss" 走 websocket（可经 Nginx 伪装成合规 WSS 流量），其余走裸 TCP。
func (cli *Client) dialTransport() (*transport.TcpTransport, error) {
	host := cli.opts.ServerHost
	port := cli.opts.ServerPort
	switch cli.opts.Transport {
	case "ws", "wss":
		scheme := "ws"
		if cli.opts.Transport == "wss" {
			scheme = "wss"
		}
		path := cli.opts.Path
		if path == "" {
			path = DefaultWsPath
		}
		url := fmt.Sprintf("%s://%s:%d%s", scheme, host, port, path)
		return transport.NewWsTransport(url, transport.WsDialOpts{SkipVerify: cli.opts.SkipVerify})
	default:
		return transport.NewTcpTransport(host, strconv.Itoa(port))
	}
}

func (cli *Client) setupTunnel(name string) {
	defer func() {
		//fmt.Println("last close====>")
		time.Sleep(3 * time.Second)
		cli.setupTunnel(name)
	}()
	// 1. auth
	// 2. prepare
	// 3. setup stub
	// 4. listen stream
	tunopts := cli.opts.Tunnels[name]
	cli.updateConsole(tunopts, "connecting stub:"+name)
	tsport, err := cli.dialTransport()
	if err != nil {
		//fmt.Println(err)
		cli.updateConsole(tunopts, "connect:"+err.Error())
		return
	}
	defer tsport.Close()

	err = auth.HandleAuthReq(tsport, cli.token())
	if err != nil {
		cli.updateConsole(tunopts, "auth:"+err.Error())
		time.Sleep(10 * time.Second)
		return
	}

	message, err := prepare.HandleTunnelReq(tsport, tunopts)
	if err != nil {
		cli.updateConsole(tunopts, "prepare:"+err.Error())
		time.Sleep(10 * time.Second)
		return
	}

	scheme := "tcp"
	if tunopts.Type == "udp" {
		scheme = "udp"
	}
	sucmsg := fmt.Sprintf("\033[32mok\033[0m, %s =>%s://127.0.0.1:%d", message, scheme, tunopts.LocalPort)
	cli.updateConsole(tunopts, sucmsg)

	sess, err := session.Client(tsport.RawConn())
	if err != nil {
		cli.updateConsole(tunopts, "session:"+err.Error())
		return
	}
	defer sess.Close()
	//cli.logger.Infof("sucmsg\n", sucmsg)
	for {
		stream, err := sess.Accept()
		if err != nil {
			// transport error
			cli.updateConsole(tunopts, "accept:"+err.Error())
			//cli.logger.Errorf("stream accept err:%s\n", err.Error())
			return
		}
		if tunopts.Type == "udp" {
			go cli.handleUdpStream(tunopts, stream, sucmsg)
		} else {
			go cli.handleStream(tunopts, stream, sucmsg)
		}
	}

}

func (cli *Client) Bootstrap() {
	var wg sync.WaitGroup

	go cli.pr.Start()

	for key, _ := range cli.opts.Tunnels {
		wg.Add(1)
		// call setupTunnel
		go func(name string) {
			defer wg.Done()
			cli.setupTunnel(name)
		}(key)
	}

	wg.Wait()
	println("all goroutine finished!")
}
