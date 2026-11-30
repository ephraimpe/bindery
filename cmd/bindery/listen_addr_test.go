package main

import "testing"

func TestListenAddr(t *testing.T) {
	cases := []struct{ bind, port, want string }{
		{"", "8787", ":8787"},
		{"0.0.0.0", "8787", ":8787"},
		{"127.0.0.1", "8787", "127.0.0.1:8787"},
		{" 127.0.0.1 ", "9000", "127.0.0.1:9000"},
		{"::1", "8787", "[::1]:8787"},
		{"[::1]", "8787", "[::1]:8787"},
	}
	for _, c := range cases {
		if got := listenAddr(c.bind, c.port); got != c.want {
			t.Errorf("listenAddr(%q, %q) = %q, want %q", c.bind, c.port, got, c.want)
		}
	}
}
