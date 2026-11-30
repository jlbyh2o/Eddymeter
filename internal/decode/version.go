package decode

import (
	"encoding/binary"
	"fmt"
)

// Version is the export protocol of a packet, detected from its header.
type Version uint16

// Export protocols. The NetFlow and IPFIX values match the version number in
// the packet header.
const (
	VersionUnknown Version = 0
	NetFlowV5      Version = 5
	NetFlowV9      Version = 9
	IPFIX          Version = 10
	// SFlow is sFlow, which has no 16-bit version number. Only sFlow v5 is
	// decoded; earlier versions are recognized and reported as unsupported.
	SFlow Version = 0xff05
)

// String returns the protocol's name, such as "NetFlow v9" or "IPFIX".
func (v Version) String() string {
	switch v {
	case NetFlowV5:
		return "NetFlow v5"
	case NetFlowV9:
		return "NetFlow v9"
	case IPFIX:
		return "IPFIX"
	case SFlow:
		return "sFlow"
	case VersionUnknown:
		return "unknown"
	}
	return fmt.Sprintf("version %d", uint16(v))
}

// DetectVersion returns the export protocol of a packet from its first bytes.
//
// NetFlow and IPFIX start with a 16-bit version number. sFlow starts with a
// 32-bit version number (2, 4, or 5), so its first two bytes are zero.
func DetectVersion(packet []byte) Version {
	if len(packet) < 2 {
		return VersionUnknown
	}
	switch v := binary.BigEndian.Uint16(packet); v {
	case 5, 9, 10:
		return Version(v)
	case 0:
		if len(packet) >= 4 {
			switch binary.BigEndian.Uint32(packet) {
			case 2, 4, 5:
				return SFlow
			}
		}
	}
	return VersionUnknown
}
