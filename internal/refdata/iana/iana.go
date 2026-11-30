// Package iana provides service names for transport ports and names for IP
// protocol numbers, from the IANA "Service Name and Transport Protocol Port
// Number" and "Assigned Internet Protocol Numbers" registries.
//
// A snapshot of both registries is embedded in the binary, so names work
// without internet access. The reference data updater can replace it with a
// newer copy downloaded from IANA.
//
// The IANA protocol registries may be freely used by any party for any
// purpose; see https://www.iana.org/help/licensing-terms.
package iana

//go:generate go run ./gen -out data

import (
	"cmp"
	"embed"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"
)

// IP protocol numbers of the transport protocols that have service names.
const (
	ProtocolTCP  uint8 = 6
	ProtocolUDP  uint8 = 17
	ProtocolSCTP uint8 = 132
)

// File names of a registry snapshot, both in the embedded copy and in a
// downloaded copy on disk.
const (
	ServicesFile  = "service-names-port-numbers.csv"
	ProtocolsFile = "protocol-numbers.csv"
	VersionFile   = "VERSION"
)

//go:embed data/*
var embedded embed.FS

// Service is one service name registered for a transport protocol and port.
type Service struct {
	// Name is the registered IANA service name, such as "https" or "domain".
	Name string
	// DisplayName is the name to show in reports, such as "HTTPS" or "DNS".
	DisplayName string
	// Protocol is the IP protocol number: 6 (TCP), 17 (UDP), or 132 (SCTP).
	Protocol uint8
	// Port is the transport port.
	Port uint16
}

// Protocol is one assigned IP protocol number.
type Protocol struct {
	Number uint8
	// Keyword is IANA's keyword, such as "TCP" or "IPv6-ICMP".
	Keyword string
	// DisplayName is the name to show in reports, such as "TCP" or "ICMPv6".
	DisplayName string
	// Description is IANA's longer description, such as "Transmission Control".
	Description string
}

// PortKey identifies a transport port: a protocol number and a port.
type PortKey struct {
	Protocol uint8
	Port     uint16
}

// Registry answers name lookups for ports and protocol numbers. It is
// immutable and safe for concurrent use.
type Registry struct {
	version   string
	services  map[PortKey]Service
	byName    map[string][]PortKey
	protocols map[uint8]Protocol
	protoName map[string]uint8
}

// New builds a registry from parsed registry entries. When a port has
// several service names, the first one is the primary name and the others are
// accepted as aliases in reverse lookups.
func New(version string, services []ServiceEntry, protocols []Protocol) *Registry {
	r := &Registry{
		version:   version,
		services:  make(map[PortKey]Service, len(services)),
		byName:    make(map[string][]PortKey),
		protocols: make(map[uint8]Protocol, len(protocols)),
		protoName: make(map[string]uint8, 2*len(protocols)),
	}

	for _, e := range services {
		display := serviceDisplayName(e.Name)
		for port := e.FirstPort; ; port++ {
			key := PortKey{Protocol: e.Protocol, Port: port}
			if _, seen := r.services[key]; !seen {
				r.services[key] = Service{Name: e.Name, DisplayName: display, Protocol: e.Protocol, Port: port}
			}
			r.addServiceName(e.Name, key)
			r.addServiceName(display, key)
			if port >= e.LastPort {
				break
			}
		}
	}
	for name, keys := range r.byName {
		slices.SortFunc(keys, comparePortKeys)
		r.byName[name] = slices.Compact(keys)
	}

	for _, p := range protocols {
		if _, seen := r.protocols[p.Number]; seen {
			continue
		}
		p.DisplayName = protocolDisplayName(p.Keyword)
		r.protocols[p.Number] = p
		for _, name := range []string{p.Keyword, p.DisplayName} {
			if _, taken := r.protoName[strings.ToLower(name)]; !taken {
				r.protoName[strings.ToLower(name)] = p.Number
			}
		}
	}
	return r
}

func (r *Registry) addServiceName(name string, key PortKey) {
	lower := strings.ToLower(name)
	r.byName[lower] = append(r.byName[lower], key)
}

func comparePortKeys(a, b PortKey) int {
	return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Protocol, b.Protocol))
}

// Load reads a registry snapshot (the files ServicesFile, ProtocolsFile, and
// VersionFile) from fsys.
func Load(fsys fs.FS) (*Registry, error) {
	version, err := fs.ReadFile(fsys, VersionFile)
	if err != nil {
		return nil, err
	}
	sf, err := fsys.Open(ServicesFile)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sf.Close() }()
	services, err := ParseServices(sf)
	if err != nil {
		return nil, err
	}
	pf, err := fsys.Open(ProtocolsFile)
	if err != nil {
		return nil, err
	}
	defer func() { _ = pf.Close() }()
	protocols, err := ParseProtocols(pf)
	if err != nil {
		return nil, err
	}
	return New(strings.TrimSpace(string(version)), services, protocols), nil
}

var embeddedRegistry = sync.OnceValue(func() *Registry {
	fsys, err := fs.Sub(embedded, "data")
	if err != nil {
		panic(fmt.Sprintf("iana: embedded registry: %v", err))
	}
	r, err := Load(fsys)
	if err != nil {
		panic(fmt.Sprintf("iana: embedded registry: %v", err))
	}
	return r
})

// Embedded returns the registry snapshot compiled into the binary.
func Embedded() *Registry {
	return embeddedRegistry()
}

// Version identifies the registry snapshot, normally the date IANA last
// changed it (YYYY-MM-DD).
func (r *Registry) Version() string {
	return r.version
}

// Service returns the primary service registered for a port.
func (r *Registry) Service(protocol uint8, port uint16) (Service, bool) {
	s, ok := r.services[PortKey{Protocol: protocol, Port: port}]
	return s, ok
}

// ServiceName returns the display name of the service registered for a port,
// such as "HTTPS" for TCP port 443, or "" if none is registered.
func (r *Registry) ServiceName(protocol uint8, port uint16) string {
	return r.services[PortKey{Protocol: protocol, Port: port}].DisplayName
}

// LookupService returns the ports registered under a service name, sorted by
// port and then protocol. The name may be an IANA service name, an alias, or
// a display name, in any letter case: "https", "HTTPS", "dns", and "domain"
// all work. It returns nil for an unknown name.
func (r *Registry) LookupService(name string) []PortKey {
	return slices.Clone(r.byName[strings.ToLower(strings.TrimSpace(name))])
}

// Services returns every registered service, one per port and protocol, in
// no particular order.
func (r *Registry) Services() iter.Seq[Service] {
	return maps.Values(r.services)
}

// ServiceCount returns the number of ports with a registered service.
func (r *Registry) ServiceCount() int {
	return len(r.services)
}

// Protocol returns the registry entry for an IP protocol number.
func (r *Registry) Protocol(number uint8) (Protocol, bool) {
	p, ok := r.protocols[number]
	return p, ok
}

// ProtocolName returns the display name of an IP protocol number, such as
// "TCP" for 6, or "" if the number is unassigned.
func (r *Registry) ProtocolName(number uint8) string {
	return r.protocols[number].DisplayName
}

// LookupProtocol returns the IP protocol number for a keyword or display
// name in any letter case, such as "tcp" or "ICMPv6".
func (r *Registry) LookupProtocol(name string) (uint8, bool) {
	n, ok := r.protoName[strings.ToLower(strings.TrimSpace(name))]
	return n, ok
}

// Protocols returns every assigned protocol number in ascending order.
func (r *Registry) Protocols() iter.Seq[Protocol] {
	return func(yield func(Protocol) bool) {
		for _, n := range slices.Sorted(maps.Keys(r.protocols)) {
			if !yield(r.protocols[n]) {
				return
			}
		}
	}
}

// serviceDisplayNames overrides the default display name (the service name in
// upper case) for services whose registered name is not what people call
// them.
var serviceDisplayNames = map[string]string{
	"domain":        "DNS",
	"domain-s":      "DNS-over-TLS",
	"bootps":        "DHCP",
	"bootpc":        "DHCP",
	"dhcpv6-client": "DHCPv6",
	"dhcpv6-server": "DHCPv6",
	"ms-wbt-server": "RDP",
	"microsoft-ds":  "SMB",
	"isakmp":        "IKE",
	"ipsec-nat-t":   "IPsec-NAT-T",
	"kerberos":      "Kerberos",
	"openvpn":       "OpenVPN",
	"www":           "HTTP",
	"www-http":      "HTTP",
	"http-alt":      "HTTP-Alt",
	"mdns":          "mDNS",
	"netbios-ns":    "NetBIOS-NS",
	"netbios-dgm":   "NetBIOS-DGM",
	"netbios-ssn":   "NetBIOS-SSN",
	"xmpp-client":   "XMPP",
	"xmpp-server":   "XMPP",
	"ms-sql-s":      "MS-SQL",
	"mysql":         "MySQL",
	"postgresql":    "PostgreSQL",
	"syslog-tls":    "Syslog-TLS",
}

func serviceDisplayName(name string) string {
	if d, ok := serviceDisplayNames[name]; ok {
		return d
	}
	return strings.ToUpper(name)
}

// protocolDisplayNames overrides IANA's keyword for protocols better known
// by another name.
var protocolDisplayNames = map[string]string{
	"IPv6-ICMP": "ICMPv6",
}

func protocolDisplayName(keyword string) string {
	if d, ok := protocolDisplayNames[keyword]; ok {
		return d
	}
	return keyword
}
