package flow

// IP protocol numbers of the transport protocols that have ports.
const (
	protoTCP     = 6
	protoUDP     = 17
	protoDCCP    = 33
	protoSCTP    = 132
	protoUDPLite = 136
)

// HasPorts reports whether an IP protocol carries source and destination
// ports.
func HasPorts(protocol uint8) bool {
	switch protocol {
	case protoTCP, protoUDP, protoDCCP, protoSCTP, protoUDPLite:
		return true
	}
	return false
}

// ServicePort picks the service side of a conversation from its two ports:
//
//   - 0 for protocols without ports (see HasPorts);
//   - if exactly one of the two ports is a known service port, that port;
//   - otherwise the lower of the two, ignoring a port of 0 (as reported for
//     unknown ports) unless both are 0.
//
// known reports whether a port is a registered service port for the
// protocol; nil means no port is known, so the lower port is used.
func ServicePort(protocol uint8, srcPort, dstPort uint16, known func(protocol uint8, port uint16) bool) uint16 {
	if !HasPorts(protocol) {
		return 0
	}
	if known != nil && srcPort != dstPort {
		srcKnown := srcPort != 0 && known(protocol, srcPort)
		dstKnown := dstPort != 0 && known(protocol, dstPort)
		switch {
		case srcKnown && !dstKnown:
			return srcPort
		case dstKnown && !srcKnown:
			return dstPort
		}
	}
	switch {
	case srcPort == 0:
		return dstPort
	case dstPort == 0:
		return srcPort
	}
	return min(srcPort, dstPort)
}
