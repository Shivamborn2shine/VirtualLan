package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
)

var (
	// Magic identifies HyperLane v1 frames.
	Magic = [4]byte{'V', 'L', 'A', 'N'}
	// CastagnoliTable leverages hardware SSE4.2 CRC32C on x86-64 CPUs.
	CastagnoliTable = crc32.MakeTable(crc32.Castagnoli)
)

const (
	Version              uint8 = 1
	DefaultDiscoveryPort       = 47890
	DefaultHTTPPort            = 47891
	DefaultDataPort            = 47892
	MulticastGroup             = "239.255.47.89"

	// Socket buffer sizes tuned for high-throughput Wi-Fi 6/7 and Gigabit+ LAN.
	SocketBufBytes = 4 * 1024 * 1024

	// File size threshold between Striped Chunk mode and Micro-File Pack-Stream.
	MicroFileThresholdBytes int64 = 2 * 1024 * 1024
	DefaultMicroPackBytes   int64 = 4 * 1024 * 1024
	MaxMicroPackFiles             = 256
)

// Opcodes for HyperLane v1 binary framing.
const (
	OpHelloLane uint8 = 1
	OpChunkData uint8 = 2
	OpMicroPack uint8 = 3
	OpAck       uint8 = 4
	OpNack      uint8 = 5
	OpLaneDone  uint8 = 6
	OpBenchData uint8 = 7
	OpBenchDone uint8 = 8
)

// Lane modes sent in OpHelloLane.
const (
	ModeTransfer  uint8 = 1
	ModeBenchmark uint8 = 2
)

// HelloLane identifies the session and lane on a newly opened data TCP socket.
// Wire format: Magic(4) + Version(1) + Op(1) + Mode(1) + LaneID(1) + TransferIDLen(1) + TransferID(N)
type HelloLane struct {
	Mode       uint8
	LaneID     uint8
	TransferID string
}

// FrameHeader precedes every data/control frame after HelloLane.
// Wire format (17 bytes):
// Op(1) + WorkID(4) + PayloadLen(4) + CRC32C(4) + Flags(4)
const FrameHeaderSize = 17

type FrameHeader struct {
	Op         uint8
	WorkID     uint32
	PayloadLen uint32
	CRC32C     uint32
	Flags      uint32
}

// ChunkMeta precedes the raw payload inside an OpChunkData frame.
// Wire format (16 bytes): FileIndex(4) + Offset(8) + RawLen(4)
const ChunkMetaSize = 16

type ChunkMeta struct {
	FileIndex uint32
	Offset    int64
	RawLen    uint32
}

// ErrBadMagic indicates a non-HyperLane connection or desynced stream.
var ErrBadMagic = errors.New("invalid HyperLane magic or version")

// Checksum returns the hardware-accelerated CRC32C digest of data.
func Checksum(data []byte) uint32 {
	return crc32.Checksum(data, CastagnoliTable)
}

// TuneTCPSocket disables Nagle and enlarges kernel send/recv buffers.
func TuneTCPSocket(conn net.Conn) {
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetReadBuffer(SocketBufBytes)
		_ = tc.SetWriteBuffer(SocketBufBytes)
		_ = tc.SetKeepAlive(true)
	}
}

// WriteHello writes a HelloLane handshake.
func WriteHello(w io.Writer, h HelloLane) error {
	tid := []byte(h.TransferID)
	if len(tid) > 255 {
		return fmt.Errorf("transferID too long: %d", len(tid))
	}
	buf := make([]byte, 9+len(tid))
	copy(buf[0:4], Magic[:])
	buf[4] = Version
	buf[5] = OpHelloLane
	buf[6] = h.Mode
	buf[7] = h.LaneID
	buf[8] = uint8(len(tid))
	copy(buf[9:], tid)
	_, err := w.Write(buf)
	return err
}

// ReadHello reads and validates a HelloLane handshake.
func ReadHello(r io.Reader) (HelloLane, error) {
	var hdr [9]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return HelloLane{}, err
	}
	if hdr[0] != Magic[0] || hdr[1] != Magic[1] || hdr[2] != Magic[2] || hdr[3] != Magic[3] || hdr[4] != Version || hdr[5] != OpHelloLane {
		return HelloLane{}, ErrBadMagic
	}
	n := int(hdr[8])
	tid := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, tid); err != nil {
			return HelloLane{}, err
		}
	}
	return HelloLane{
		Mode:       hdr[6],
		LaneID:     hdr[7],
		TransferID: string(tid),
	}, nil
}

// WriteFrameHeader encodes a 17-byte FrameHeader into dst (must be >= FrameHeaderSize) and writes it.
func EncodeFrameHeader(dst []byte, fh FrameHeader) {
	dst[0] = fh.Op
	binary.BigEndian.PutUint32(dst[1:5], fh.WorkID)
	binary.BigEndian.PutUint32(dst[5:9], fh.PayloadLen)
	binary.BigEndian.PutUint32(dst[9:13], fh.CRC32C)
	binary.BigEndian.PutUint32(dst[13:17], fh.Flags)
}

// ReadFrameHeader reads a 17-byte FrameHeader from r.
func ReadFrameHeader(r io.Reader, scratch *[FrameHeaderSize]byte) (FrameHeader, error) {
	if _, err := io.ReadFull(r, scratch[:]); err != nil {
		return FrameHeader{}, err
	}
	return FrameHeader{
		Op:         scratch[0],
		WorkID:     binary.BigEndian.Uint32(scratch[1:5]),
		PayloadLen: binary.BigEndian.Uint32(scratch[5:9]),
		CRC32C:     binary.BigEndian.Uint32(scratch[9:13]),
		Flags:      binary.BigEndian.Uint32(scratch[13:17]),
	}, nil
}

// WriteAck sends a compact OpAck or OpNack frame.
func WriteAck(w io.Writer, op uint8, workID uint32) error {
	var buf [FrameHeaderSize]byte
	EncodeFrameHeader(buf[:], FrameHeader{
		Op:     op,
		WorkID: workID,
	})
	_, err := w.Write(buf[:])
	return err
}

// WriteBenchDone replies with server-measured byte count and elapsed milliseconds.
func WriteBenchDone(w io.Writer, totalBytes uint64, elapsedMs uint32) error {
	var buf [FrameHeaderSize + 12]byte
	EncodeFrameHeader(buf[:FrameHeaderSize], FrameHeader{
		Op:         OpBenchDone,
		PayloadLen: 12,
	})
	binary.BigEndian.PutUint64(buf[FrameHeaderSize:FrameHeaderSize+8], totalBytes)
	binary.BigEndian.PutUint32(buf[FrameHeaderSize+8:FrameHeaderSize+12], elapsedMs)
	_, err := w.Write(buf[:])
	return err
}

// EncodeChunkMeta writes ChunkMeta into dst (must be >= ChunkMetaSize).
func EncodeChunkMeta(dst []byte, m ChunkMeta) {
	binary.BigEndian.PutUint32(dst[0:4], m.FileIndex)
	binary.BigEndian.PutUint64(dst[4:12], uint64(m.Offset))
	binary.BigEndian.PutUint32(dst[12:16], m.RawLen)
}

// DecodeChunkMeta parses ChunkMeta from src (must be >= ChunkMetaSize).
func DecodeChunkMeta(src []byte) ChunkMeta {
	return ChunkMeta{
		FileIndex: binary.BigEndian.Uint32(src[0:4]),
		Offset:    int64(binary.BigEndian.Uint64(src[4:12])),
		RawLen:    binary.BigEndian.Uint32(src[12:16]),
	}
}
