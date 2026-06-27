package protocol

const (
	AUTH_REQ = 0x0 // start auth
	AUTH_RES = 0x1 // auth response

	TUNNEL_REQ = 0xa6 // start tunnel
	TUNNEL_RES = 0xa9 // response tunnel
)

/**
 * 握手帧格式（仍使用 transport.TcpTransport 的 2 字节长度前缀分帧）。
 * yamux 接管 raw conn 之前，仅用于 AUTH / TUNNEL 协商。
 *
 * @param {*} AUTH_REQ frame
 * |<--type[1]-->|--status(1)--|<------auth token------>|
 * |----- 1 -----|------0------|----------s2------------|
 *
 * @param {*} AUTH_RES frame
 * |<--type[1]-->|--status(1)--|<--------message------->|
 * |----- 1 -----|-----1/2-----|----------s2------------|
 *
 * @param {*} TUNNEL_REQ frame
 * |<--type[1]-->|----pro----|----- port/subdomain-----|
 * |----- 1 -----|----- 1----|--------name:port--------|
 * |----- 1 -----|----- 1----|--------name:domain------|
 *
 * @param {*} TUNNEL_RES frame
 * |<--type[1]-->|----status----|------message-------|
 * |----- 1 -----|----- 1-------|--------------------|
 */
