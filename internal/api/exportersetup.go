package api

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/jlbyh2o/Flowalyzer/internal/setuphelp"
)

// WithExporterSetup adds the API that helps admins point exporters at this
// server. listeners returns the UDP addresses the flow collector listens on;
// sflowPorts, which may be nil, returns those of its ports meant for sFlow;
// listenProblems, which may be nil, explains why configured flow ports could
// not be opened. Ports that aren't open are never offered. Any signed-in
// user can read it.
//
//	GET /api/exporter-setup                      this server's addresses and flow ports
//	GET /api/exporter-setup/mikrotik?address=&port=
//	                                             RouterOS commands for a MikroTik router
func WithExporterSetup(logger *slog.Logger, listeners func() []netip.AddrPort, sflowPorts func() []uint16,
	listenProblems func() []string,
) Option {
	if sflowPorts == nil {
		sflowPorts = func() []uint16 { return nil }
	}
	if listenProblems == nil {
		listenProblems = func() []string { return nil }
	}
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/exporter-setup", handleExporterSetup(logger, listeners, sflowPorts, listenProblems))
		rt.user(http.MethodGet, "/api/exporter-setup/mikrotik", handleMikroTikSetup(logger, listeners, sflowPorts))
	}
}

type serverAddressJSON struct {
	Address   string `json:"address"`
	Interface string `json:"interface"`
}

type exporterSetupResponse struct {
	// Addresses are the server's addresses, best guess first.
	Addresses []serverAddressJSON `json:"addresses"`
	// Ports are the UDP ports the collector listens on. Each accepts
	// NetFlow v5, v9, IPFIX, and sFlow v5.
	Ports []uint16 `json:"ports"`
	// SFlowPorts are the ports among Ports that are meant for sFlow, such
	// as 6343. It is empty when none is set aside for sFlow.
	SFlowPorts []uint16 `json:"sflow_ports"`
	// SuggestedPort is the NetFlow and IPFIX port to suggest, or 0 if the
	// collector isn't listening.
	SuggestedPort uint16 `json:"suggested_port"`
	// ListenProblems explains why configured ports are missing from Ports.
	ListenProblems []string `json:"listen_problems"`
}

// suggestedPort returns the NetFlow and IPFIX port to suggest: one of
// ports that isn't meant for sFlow, if there is one.
func suggestedPort(ports, sflowPorts []uint16) uint16 {
	netflow := slices.DeleteFunc(slices.Clone(ports), func(p uint16) bool { return slices.Contains(sflowPorts, p) })
	if len(netflow) == 0 {
		netflow = ports
	}
	return setuphelp.SuggestedPort(netflow)
}

// listeningAddresses returns the server's addresses, best guess first, that
// the collector receives flows on through at least one of its ports.
func listeningAddresses(r *http.Request, listeners []netip.AddrPort) ([]setuphelp.ServerAddress, error) {
	addrs, err := setuphelp.ServerAddresses(requestLocalAddr(r))
	if err != nil {
		return nil, err
	}
	ports := setuphelp.ListenPorts(listeners)
	return slices.DeleteFunc(addrs, func(a setuphelp.ServerAddress) bool {
		return !slices.ContainsFunc(ports, func(p uint16) bool {
			return setuphelp.Listening(listeners, a.Addr, p)
		})
	}), nil
}

func handleExporterSetup(logger *slog.Logger, listeners func() []netip.AddrPort, sflowPorts func() []uint16,
	listenProblems func() []string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		active := listeners()
		addrs, err := listeningAddresses(r, active)
		if err != nil {
			writeSetupError(w, logger, err)
			return
		}
		ports := setuphelp.ListenPorts(active)
		sflow := slices.DeleteFunc(slices.Clone(sflowPorts()), func(p uint16) bool { return !slices.Contains(ports, p) })
		if sflow == nil {
			sflow = []uint16{}
		}
		problems := listenProblems()
		if problems == nil {
			problems = []string{}
		}
		resp := exporterSetupResponse{
			Addresses:      make([]serverAddressJSON, len(addrs)),
			Ports:          ports,
			SFlowPorts:     sflow,
			SuggestedPort:  suggestedPort(ports, sflow),
			ListenProblems: problems,
		}
		for i, a := range addrs {
			resp.Addresses[i] = serverAddressJSON{Address: a.Addr.String(), Interface: a.Interface}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

type mikroTikSetupResponse struct {
	Address string `json:"address"`
	Port    uint16 `json:"port"`
	// Listening reports whether the collector receives packets sent to
	// Address and Port.
	Listening           bool   `json:"listening"`
	ActiveFlowTimeout   string `json:"active_flow_timeout"`
	InactiveFlowTimeout string `json:"inactive_flow_timeout"`
	Setup               string `json:"setup"`
	Undo                string `json:"undo"`
	Verify              string `json:"verify"`
}

// handleMikroTikSetup returns RouterOS commands for the address and port in
// the query. Without an address, it uses the server's best-guess address;
// without a port, the suggested one.
func handleMikroTikSetup(logger *slog.Logger, listeners func() []netip.AddrPort, sflowPorts func() []uint16) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		active := listeners()
		ports := setuphelp.ListenPorts(active)
		query := r.URL.Query()

		var addr netip.Addr
		if s := query.Get("address"); s != "" {
			var err error
			if addr, err = setuphelp.ParseAddress(s); err != nil {
				writeSetupError(w, logger, err)
				return
			}
		} else {
			addrs, err := listeningAddresses(r, active)
			if err != nil {
				writeSetupError(w, logger, err)
				return
			}
			if len(addrs) == 0 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "this server has no usable address; enter one"})
				return
			}
			addr = addrs[0].Addr
		}

		port := suggestedPort(ports, sflowPorts())
		if s := strings.TrimSpace(query.Get("port")); s != "" {
			p, err := strconv.ParseUint(s, 10, 16)
			if err != nil || p == 0 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "enter a port from 1 to 65535"})
				return
			}
			port = uint16(p)
		}
		if port == 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "the flow collector isn't listening on any port; enter one"})
			return
		}

		script, err := setuphelp.MikroTikScript(setuphelp.MikroTikOptions{Addr: addr, Port: port, ListenPorts: ports})
		if err != nil {
			writeSetupError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, mikroTikSetupResponse{
			Address:             addr.String(),
			Port:                port,
			Listening:           setuphelp.Listening(active, addr, port),
			ActiveFlowTimeout:   setuphelp.MikroTikActiveTimeout,
			InactiveFlowTimeout: setuphelp.MikroTikInactiveTimeout,
			Setup:               script.Setup,
			Undo:                script.Undo,
			Verify:              script.Verify,
		})
	}
}

// requestLocalAddr returns the server address the request arrived on, or
// the zero Addr if it isn't known. Behind a reverse proxy on the same host,
// the connection arrives on loopback; the Host header then tells which
// address the browser used, if it is an IP address.
func requestLocalAddr(r *http.Request) netip.Addr {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if ap, err := netip.ParseAddrPort(a.String()); err == nil {
			if addr := ap.Addr().Unmap(); !addr.IsLoopback() && !addr.IsUnspecified() {
				return addr
			}
		}
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	addr, _ := netip.ParseAddr(strings.Trim(host, "[]"))
	return addr.Unmap()
}

func writeSetupError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if input, ok := errors.AsType[*setuphelp.InputError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: input.Message})
		return
	}
	logger.Error("request failed", slog.Any("error", err))
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
}
