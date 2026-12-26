package proxytest

import (
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
)

const stunMagic = 0x2112A442

// STUN 是本机的假 STUN 服务器。它像真的一样告诉网页“你的地址是什么”，所以浏览器绕过代理时，
// 网页能拿到本机地址。监听所有网卡，因为各个 WebRTC 策略用的网卡不一样。
type STUN struct {
	Port    int
	packets atomic.Int32
}

func NewSTUN(t testing.TB) *STUN {
	t.Helper()
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	server := &STUN{Port: conn.LocalAddr().(*net.UDPAddr).Port}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buffer := make([]byte, 2048)
		for {
			size, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			server.packets.Add(1)
			if reply := stunReply(buffer[:size], from.(*net.UDPAddr)); reply != nil {
				_, _ = conn.WriteTo(reply, from)
			}
		}
	}()
	return server
}

// Packets 是收到的包数。只有绕过代理直接发出来的才会到这里。
func (s *STUN) Packets() int32 { return s.packets.Load() }

// stunReply 回答“查询我的地址”的请求（RFC 5389 的 Binding），其他的不理。
func stunReply(request []byte, from *net.UDPAddr) []byte {
	ip := from.IP.To4()
	if len(request) < 20 || binary.BigEndian.Uint16(request) != 1 || binary.BigEndian.Uint32(request[4:]) != stunMagic || ip == nil {
		return nil
	}
	reply := make([]byte, 32)
	binary.BigEndian.PutUint16(reply, 0x0101)
	binary.BigEndian.PutUint16(reply[2:], 12)
	copy(reply[4:20], request[4:20])
	binary.BigEndian.PutUint16(reply[20:], 0x0020) // XOR-MAPPED-ADDRESS
	binary.BigEndian.PutUint16(reply[22:], 8)
	reply[25] = 1
	binary.BigEndian.PutUint16(reply[26:], uint16(from.Port)^uint16(stunMagic>>16))
	binary.BigEndian.PutUint32(reply[28:], binary.BigEndian.Uint32(ip)^stunMagic)
	return reply
}
