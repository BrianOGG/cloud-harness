package browser

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxWebsocketMessage = 64 << 20

// websocketConn is the small RFC 6455 client needed by the CDP transport. It
// does not negotiate extensions, so frames are never compressed.
type websocketConn struct {
	conn net.Conn
	br   *bufio.Reader

	writeMu sync.Mutex
	closed  bool
}

func dialWebsocket(ctx context.Context, raw string) (*websocketConn, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ws" || u.Host == "" {
		return nil, fmt.Errorf("invalid DevTools websocket URL")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		if !strings.EqualFold(host, "localhost") {
			return nil, fmt.Errorf("DevTools websocket host is not loopback")
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return nil, err
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	request := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := io.WriteString(conn, request); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	statusLine = strings.TrimRight(statusLine, "\r\n")
	parts := strings.SplitN(statusLine, " ", 3)
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "HTTP/") {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid DevTools websocket response")
	}
	statusCode, err := strconv.Atoi(parts[1])
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid DevTools websocket status")
	}
	headers := map[string][]string{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok {
			headers[strings.ToLower(strings.TrimSpace(name))] = append(headers[strings.ToLower(strings.TrimSpace(name))], strings.TrimSpace(value))
		}
	}
	if statusCode != 101 || !headerToken(headers, "upgrade", "websocket") || !headerToken(headers, "connection", "upgrade") {
		_ = conn.Close()
		return nil, fmt.Errorf("DevTools websocket upgrade failed with %s", statusLine)
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if len(headers["sec-websocket-accept"]) != 1 || headers["sec-websocket-accept"][0] != base64.StdEncoding.EncodeToString(sum[:]) {
		_ = conn.Close()
		return nil, fmt.Errorf("DevTools websocket accept key mismatch")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &websocketConn{conn: conn, br: br}, nil
}

func headerToken(h map[string][]string, name, want string) bool {
	for _, value := range h[name] {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), want) {
				return true
			}
		}
	}
	return false
}

func (c *websocketConn) writeText(payload []byte) error {
	return c.writeFrame(0x1, payload)
}

func (c *websocketConn) writeControl(opcode byte, payload []byte) error {
	if len(payload) > 125 {
		payload = payload[:125]
	}
	return c.writeFrame(opcode, payload)
}

func (c *websocketConn) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed {
		return io.ErrClosedPipe
	}
	header := []byte{0x80 | opcode}
	length := len(payload)
	switch {
	case length < 126:
		header = append(header, 0x80|byte(length))
	case length <= 0xffff:
		header = append(header, 0x80|126, byte(length>>8), byte(length))
	default:
		header = append(header, 0x80|127, 0, 0, 0, 0, byte(uint64(length)>>24), byte(uint64(length)>>16), byte(uint64(length)>>8), byte(uint64(length)))
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if err := writeAll(c.conn, header); err != nil {
		return err
	}
	return writeAll(c.conn, masked)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (c *websocketConn) readMessage() ([]byte, error) {
	var message []byte
	var messageOpcode byte
	for {
		fin, opcode, payload, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case 0x0: // continuation
			if messageOpcode == 0 {
				return nil, fmt.Errorf("unexpected websocket continuation frame")
			}
			if len(message)+len(payload) > maxWebsocketMessage {
				return nil, fmt.Errorf("websocket message exceeds 64 MiB")
			}
			message = append(message, payload...)
			if fin {
				return message, nil
			}
		case 0x1, 0x2: // text or binary
			if messageOpcode != 0 {
				return nil, fmt.Errorf("interleaved websocket data frames")
			}
			if len(payload) > maxWebsocketMessage {
				return nil, fmt.Errorf("websocket message exceeds 64 MiB")
			}
			if fin {
				return payload, nil
			}
			messageOpcode = opcode
			message = append(message[:0], payload...)
		case 0x8: // close
			_ = c.writeControl(0x8, payload)
			return nil, io.EOF
		case 0x9: // ping
			if err := c.writeControl(0xA, payload); err != nil {
				return nil, err
			}
		case 0xA: // pong
			continue
		default:
			return nil, fmt.Errorf("unsupported websocket opcode %d", opcode)
		}
	}
}

func (c *websocketConn) readFrame() (bool, byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(c.br, head[:]); err != nil {
		return false, 0, nil, err
	}
	fin := head[0]&0x80 != 0
	if head[0]&0x70 != 0 {
		return false, 0, nil, fmt.Errorf("websocket extensions were not negotiated")
	}
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		var raw [2]byte
		if _, err := io.ReadFull(c.br, raw[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(raw[:]))
	case 127:
		var raw [8]byte
		if _, err := io.ReadFull(c.br, raw[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(raw[:])
	}
	if opcode >= 0x8 {
		if !fin || length > 125 {
			return false, 0, nil, fmt.Errorf("invalid websocket control frame")
		}
	} else if length > maxWebsocketMessage {
		return false, 0, nil, fmt.Errorf("websocket frame exceeds 64 MiB")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, opcode, payload, nil
}

func (c *websocketConn) Close() error {
	c.writeMu.Lock()
	if c.closed {
		c.writeMu.Unlock()
		return nil
	}
	c.closed = true
	c.writeMu.Unlock()
	return c.conn.Close()
}
