package domain

import (
	"net/url"
	"strconv"
	"strings"
)

// fallbackEntryHost is the host used when neither a public address nor a
// request host is known (a guide rendered outside any request).
const fallbackEntryHost = "odea.example"

// EntryBaseURL decides the address placed in what is handed to a guest: the
// entry link, the ready-to-send message and the agent guide.
//
// A configured public address wins everywhere. It is used only when it is a
// bare origin (http or https scheme, a host, an optional port from 1 to 65535; no user info,
// path, query or fragment), so a mistyped value never produces a broken link:
// it is ignored and the address of the request is used, as before.
//
// Without a usable public address the request decides: its scheme is https
// when the connection or the forwarded protocol says so, its host is the Host
// header, and an empty host falls back to a placeholder.
func EntryBaseURL(publicURL string, requestSecure bool, requestHost string) string {
	if origin, ok := publicOrigin(publicURL); ok {
		return origin
	}
	scheme := "http"
	if requestSecure {
		scheme = "https"
	}
	host := strings.TrimSpace(requestHost)
	if host == "" {
		host = fallbackEntryHost
	}
	return scheme + "://" + host
}

// publicOrigin returns the normalized origin of a configured public address.
func publicOrigin(raw string) (string, bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	if !validOriginPort(u) {
		return "", false
	}
	return scheme + "://" + strings.ToLower(u.Host), true
}

// validOriginPort accepts an origin without a port, or with one from 1 to
// 65535; a trailing colon (empty port) is refused.
func validOriginPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	port := u.Port()
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}
