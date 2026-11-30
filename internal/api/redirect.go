package api

import (
	"net"
	"net/http"
	"strings"
)

// RedirectToHTTPS returns the handler for the plain HTTP listener. It
// redirects every request to the same host, path, and query on httpsPort.
//
// The redirect is temporary (307) rather than permanent, because the HTTPS
// port can be changed and browsers cache permanent redirects. No
// Strict-Transport-Security header is sent anywhere: with a self-signed
// certificate it would stop browsers from letting users accept the
// certificate.
func RedirectToHTTPS(httpsPort string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, ok := requestHostname(r.Host)
		if !ok {
			http.Error(w, "invalid Host header", http.StatusBadRequest)
			return
		}
		if httpsPort != "443" {
			host = net.JoinHostPort(host, httpsPort)
		} else if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		target := "https://" + host + r.URL.RequestURI()
		w.Header().Set("Cache-Control", "no-store")
		// The target is the host the client already asked for, checked by
		// requestHostname, so this is not an open redirect.
		http.Redirect(w, r, target, http.StatusTemporaryRedirect) //nolint:gosec // See above.
	})
}

// requestHostname returns the host name or IP address from a Host header,
// without the port. It rejects values that are not plain host names or IP
// addresses, so the redirect cannot be pointed at an arbitrary URL.
func requestHostname(hostport string) (string, bool) {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	} else if strings.HasPrefix(hostport, "[") && strings.HasSuffix(hostport, "]") {
		host = hostport[1 : len(hostport)-1]
	}
	if host == "" {
		return "", false
	}
	if net.ParseIP(host) != nil {
		return host, true
	}
	for _, c := range host {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '.' && c != '_' {
			return "", false
		}
	}
	return host, true
}
