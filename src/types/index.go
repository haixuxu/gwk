package types

const (
	STATUS_OK     uint8 = 0x1
	STATUS_FAILED uint8 = 0x2
)

type ClientOpts struct {
	LogLevel   string                 `json:"logLevel"`
	ServerHost string                 `json:"serverHost"`
	ServerPort int                    `json:"serverPort"`
	Tunnels    map[string]*TunnelOpts `json:"tunnels"`
	// Token 鉴权令牌；为空时回退到内置默认值。
	Token string `json:"token"`
	// Transport 控制/隧道通道传输方式："tcp"（默认裸 TCP）、"ws"（明文 websocket）、"wss"（TLS websocket）。
	Transport string `json:"transport"`
	// Path websocket 升级路径（transport 为 ws/wss 时生效），默认 "/websocket"。
	Path string `json:"path"`
	// SkipVerify 为 wss 时跳过 TLS 证书校验（自签证书/调试）。
	SkipVerify bool `json:"skipVerify"`
}

type TunnelOpts struct {
	Name       string `json:"string"`
	Type       string `json:"type"`
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
	Subdomain  string `json:"subdomain,omitempty"`
	Status     string
}

func GetTypeByNo(ptype uint8) string {
	switch ptype {
	case 0x1:
		return "tcp"
	case 0x3:
		return "udp"
	default:
		return "web"
	}
}

func (tunopts *TunnelOpts) GetTypeNo() uint8 {
	switch tunopts.Type {
	case "tcp":
		return 0x1
	case "udp":
		return 0x3
	default:
		return 0x2
	}
}

type ServerOpts struct {
	LogLevel   string `json:"logLevel"`
	ServerHost string `json:"serverHost"`
	ServerPort int    `json:"serverPort"`
	HttpAddr   int    `json:"httpAddr"`
	HttpsAddr  int    `json:"httpsAddr"`
	TlsCA      string `json:"tlsCA"`
	TlsCrt     string `json:"tlsCrt"`
	TlsKey     string `json:"tlsKey"`
	// Token 期望的鉴权令牌；为空时回退到内置默认值。
	Token string `json:"token"`
	// Transport 控制/隧道通道传输方式："tcp"（默认裸 TCP）或 "ws"（明文 websocket，通常前置 Nginx 终止 TLS）。
	Transport string `json:"transport"`
	// Path websocket 升级路径（transport 为 ws 时生效），默认 "/websocket"。
	Path string `json:"path"`
}

// DefaultToken 是未显式配置 token 时使用的内置默认令牌（向后兼容）。
const DefaultToken = "test:test123"

// DefaultWsPath 是 websocket 传输的默认升级路径。
const DefaultWsPath = "/websocket"

type StatusMsg struct {
	Status  uint8
	Message string
}
