package main

import (
	"net"
	"strings"
)

// listenAddr joins BINDERY_BIND and BINDERY_PORT. An empty bind keeps the
// upstream behaviour of listening on every interface; 127.0.0.1 keeps Bindery
// reachable only through a proxy on the same machine (kindle fork, K5).
func listenAddr(bind, port string) string {
	bind = strings.TrimSpace(bind)
	if bind == "" || bind == "0.0.0.0" {
		return ":" + port
	}
	return net.JoinHostPort(strings.Trim(bind, "[]"), port)
}
