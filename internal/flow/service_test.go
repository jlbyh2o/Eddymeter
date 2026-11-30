package flow

import "testing"

func TestServicePort(t *testing.T) {
	known := func(protocol uint8, port uint16) bool {
		switch port {
		case 53, 80, 443, 3389:
			return true
		case 5353:
			return protocol == protoUDP
		}
		return false
	}
	tests := []struct {
		name     string
		protocol uint8
		src, dst uint16
		known    func(uint8, uint16) bool
		want     uint16
	}{
		{"client to server", protoTCP, 52000, 443, known, 443},
		{"server to client", protoTCP, 443, 52000, known, 443},
		{"known port above the other", protoTCP, 1024, 3389, known, 3389},
		{"both known: lower", protoTCP, 80, 443, known, 80},
		{"neither known: lower", protoUDP, 40000, 30000, known, 30000},
		{"known only for one protocol", protoTCP, 5353, 6000, known, 5353},
		{"known for UDP", protoUDP, 6000, 5353, known, 5353},
		{"same port both sides", protoUDP, 53, 53, known, 53},
		{"no predicate: lower", protoTCP, 52000, 443, nil, 443},
		{"no predicate: lower even if ephemeral", protoTCP, 52000, 60000, nil, 52000},
		{"zero source port", protoUDP, 0, 40000, known, 40000},
		{"zero destination port", protoUDP, 40000, 0, known, 40000},
		{"both zero", protoUDP, 0, 0, known, 0},
		{"ICMP has no ports", 1, 0, 771, known, 0},
		{"GRE has no ports", 47, 1, 2, known, 0},
		{"ICMPv6", 58, 128, 0, known, 0},
		{"SCTP", protoSCTP, 38412, 36412, nil, 36412},
		{"DCCP", protoDCCP, 5004, 40000, nil, 5004},
		{"UDP-Lite", protoUDPLite, 1, 2, nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ServicePort(tt.protocol, tt.src, tt.dst, tt.known); got != tt.want {
				t.Errorf("ServicePort(%d, %d, %d) = %d, want %d", tt.protocol, tt.src, tt.dst, got, tt.want)
			}
		})
	}
}
