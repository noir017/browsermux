package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const cdpTimeout = 10 * time.Second

// cdpMessage 是调试协议里的一条请求、回应或事件。
type cdpMessage struct {
	ID        *int64          `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// cdpTarget 是浏览器里的一个标签页、后台脚本等。
type cdpTarget struct {
	ID     string `json:"targetId"`
	Type   string `json:"type"`
	URL    string `json:"url"`
	Opener string `json:"openerId"`
	// User 是所属用户在这次运行里的编号，每次打开浏览器都不同。
	User string `json:"browserContextId"`
}

// cdpConn 是一条调试连接，可以同时从几个协程写。
type cdpConn struct {
	*websocket.Conn
	writing sync.Mutex
}

func (c *cdpConn) send(message cdpMessage) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	return c.WriteJSON(message)
}

// cdpClient 在一条连接上发请求并等回应，忽略事件。
type cdpClient struct {
	conn    *cdpConn
	closed  chan struct{}
	mu      sync.Mutex
	lastID  int64
	waiting map[int64]chan cdpMessage
}

func dialCDP(url string) (*cdpClient, error) {
	dialer := websocket.Dialer{HandshakeTimeout: cdpTimeout}
	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		return nil, err
	}
	client := &cdpClient{conn: &cdpConn{Conn: conn}, closed: make(chan struct{}), waiting: map[int64]chan cdpMessage{}}
	go client.read()
	return client, nil
}

// dialBrowser 连接整个浏览器，而不是某个网页。
func dialBrowser(port int) (*cdpClient, error) {
	client := http.Client{Timeout: time.Second}
	response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var version struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(response.Body).Decode(&version); err != nil {
		return nil, err
	}
	return dialCDP(version.URL)
}

func (c *cdpClient) read() {
	defer close(c.closed)
	for {
		var message cdpMessage
		if err := c.conn.ReadJSON(&message); err != nil {
			_ = c.conn.Close()
			return
		}
		if message.ID == nil {
			continue
		}
		c.mu.Lock()
		reply := c.waiting[*message.ID]
		delete(c.waiting, *message.ID)
		c.mu.Unlock()
		if reply != nil {
			reply <- message
		}
	}
}

func (c *cdpClient) call(method string, params, result any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	reply := make(chan cdpMessage, 1)
	c.mu.Lock()
	c.lastID++
	id := c.lastID
	c.waiting[id] = reply
	c.mu.Unlock()
	if err := c.conn.send(cdpMessage{ID: &id, Method: method, Params: encoded}); err != nil {
		return err
	}
	select {
	case message := <-reply:
		if message.Error != nil {
			return errors.New(message.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(message.Result, result)
	case <-c.closed:
		return errors.New("浏览器已经断开")
	case <-time.After(cdpTimeout):
		return fmt.Errorf("浏览器没有回应 %s", method)
	}
}
