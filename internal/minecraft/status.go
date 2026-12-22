package minecraft

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"time"
)

// Server List Ping uses the game port, without Query, RCON or console commands.
// A missing count is distinct from a successful response with no players.
func onlinePlayers(port int64) *int {
	if port < 1024 || port > 65535 {
		return nil
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp4", "127.0.0.1:"+strconv.FormatInt(port, 10))
	if err != nil {
		return nil
	}
	defer conn.Close()
	if conn.SetDeadline(deadline) != nil {
		return nil
	}

	// Handshake: packet ID 0, protocol -1 (version discovery), host, port,
	// next state 1 (status). Follow with a one-byte status request (ID 0).
	packet := []byte{0, 0xff, 0xff, 0xff, 0xff, 0x0f, 9}
	packet = append(packet, "127.0.0.1"...)
	packet = binary.BigEndian.AppendUint16(packet, uint16(port))
	packet = append(packet, 1)
	request := append([]byte{byte(len(packet))}, packet...)
	if _, err := conn.Write(append(request, 1, 0)); err != nil {
		return nil
	}
	return readPlayers(conn)
}

func readPlayers(r io.Reader) *int {
	in := bufio.NewReader(r)
	// Status lengths are positive Minecraft VarInts, at most three bytes.
	size, err := binary.ReadUvarint(in)
	if err != nil || size < 2 || size > 128*1024 {
		return nil
	}
	frame := make([]byte, size)
	if _, err := io.ReadFull(in, frame); err != nil || frame[0] != 0 {
		return nil
	}
	length, n := binary.Uvarint(frame[1:])
	if n <= 0 || n > 3 || length != uint64(len(frame)-1-n) {
		return nil
	}
	var status struct {
		Players struct {
			Online *int32 `json:"online"`
		} `json:"players"`
	}
	if json.Unmarshal(frame[1+n:], &status) != nil || status.Players.Online == nil || *status.Players.Online < 0 {
		return nil
	}
	count := int(*status.Players.Online)
	return &count
}
