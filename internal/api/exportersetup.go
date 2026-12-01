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

	"github.com/jlbyh2o/Eddymeter/internal/setuphelp"
)

// WithExporterSetup adds the API that helps admins point exporters at this
// server. listeners returns the UDP addresses the flow collector listens on;
// sflowPorts, which may be nil, returns those of its ports meant for sFlow;
// listenProblems, which may be nil, explains why configured flow ports could
// not be opened. Ports that aren't open are never offered. Any signed-in
// user can read it.
//
//	GET /api/exporter-setup                      this server's addresses and flow ports
//	GET /api/exporter-setup/scripts/{guide}?address=&port=
//	                                             commands that send a device's flows here; guide is a
//	                                             setuphelp.Guide ID, such as "mikrotik"
//	GET /api/exporter-setup/mikrotik?address=&port=
//	                                             the same for MikroTik RouterOS, with its flow timeouts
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
		rt.user(http.MethodGet, "/api/exporter-setup/scripts/{guide}", handleScriptSetup(logger, listeners, sflowPorts))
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

type scriptSetupResponse struct {
	// Guide is the setuphelp.Guide ID.
	Guide   string `json:"guide"`
	Address string `json:"address"`
	Port    uint16 `json:"port"`
	// Listening reports whether the collector receives packets sent to
	// Address and Port.
	Listening bool   `json:"listening"`
	Setup     string `json:"setup"`
	Undo      string `json:"undo"`
	Verify    string `json:"verify"`
}

type mikroTikSetupResponse struct {
	scriptSetupResponse
	ActiveFlowTimeout   string `json:"active_flow_timeout"`
	InactiveFlowTimeout string `json:"inactive_flow_timeout"`
}

// handleScriptSetup returns the commands of the guide in the path for the
// address and port in the query.
func handleScriptSetup(logger *slog.Logger, listeners func() []netip.AddrPort, sflowPorts func() []uint16) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guide, ok := setuphelp.LookupGuide(r.PathValue("guide"))
		if !ok {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "there are no commands for this device type"})
			return
		}
		if resp, ok := scriptSetup(w, r, logger, guide, listeners(), sflowPorts()); ok {
			writeJSON(w, http.StatusOK, resp)
		}
	}
}

// handleMikroTikSetup is handleScriptSetup for MikroTik, with the flow
// timeouts its commands set.
func handleMikroTikSetup(logger *slog.Logger, listeners func() []netip.AddrPort, sflowPorts func() []uint16) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if resp, ok := scriptSetup(w, r, logger, setuphelp.MikroTik, listeners(), sflowPorts()); ok {
			writeJSON(w, http.StatusOK, mikroTikSetupResponse{
				scriptSetupResponse: resp,
				ActiveFlowTimeout:   setuphelp.MikroTikActiveTimeout,
				InactiveFlowTimeout: setuphelp.MikroTikInactiveTimeout,
			})
		}
	}
}

// scriptSetup returns guide's commands for the address and port in the
// query. Without an address, it uses the server's best-guess address;
// without a port, the suggested one. If the request is bad, it writes the
// error and returns false.
func scriptSetup(w http.ResponseWriter, r *http.Request, logger *slog.Logger, guide setuphelp.Guide,
	active []netip.AddrPort, sflowPorts []uint16,
) (scriptSetupResponse, bool) {
	ports := setuphelp.ListenPorts(active)
	query := r.URL.Query()

	var addr netip.Addr
	if s := query.Get("address"); s != "" {
		var err error
		if addr, err = setuphelp.ParseAddress(s); err != nil {
			writeSetupError(w, logger, err)
			return scriptSetupResponse{}, false
		}
	} else {
		addrs, err := listeningAddresses(r, active)
		if err != nil {
			writeSetupError(w, logger, err)
			return scriptSetupResponse{}, false
		}
		if len(addrs) == 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "this server has no usable address; enter one"})
			return scriptSetupResponse{}, false
		}
		addr = addrs[0].Addr
	}

	port := suggestedPort(ports, sflowPorts)
	if s := strings.TrimSpace(query.Get("port")); s != "" {
		p, err := strconv.ParseUint(s, 10, 16)
		if err != nil || p == 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "enter a port from 1 to 65535"})
			return scriptSetupResponse{}, false
		}
		port = uint16(p)
	}
	if port == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "the flow collector isn't listening on any port; enter one"})
		return scriptSetupResponse{}, false
	}

	script, err := guide.Flow(setuphelp.FlowOptions{Addr: addr, Port: port, ListenPorts: ports})
	if err != nil {
		writeSetupError(w, logger, err)
		return scriptSetupResponse{}, false
	}
	return scriptSetupResponse{
		Guide:     guide.ID,
		Address:   addr.String(),
		Port:      port,
		Listening: setuphelp.Listening(active, addr, port),
		Setup:     script.Setup,
		Undo:      script.Undo,
		Verify:    script.Verify,
	}, true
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
