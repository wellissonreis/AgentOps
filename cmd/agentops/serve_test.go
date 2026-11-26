package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestServeLoopbackOnly(t *testing.T) {
	for addr, want := range map[string]string{"127.0.0.1:8787": "127.0.0.1:8787", "localhost:0": "127.0.0.1:0", "[::1]:1": "[::1]:1"} {
		if got, err := loopback(addr); err != nil || got != want {
			t.Errorf("%s: %q %v", addr, got, err)
		}
	}
	for _, addr := range []string{":8787", "0.0.0.0:8787", "[::]:8787", "192.168.0.2:8787", "example.com:80", "127.0.0.2:80", "8787"} {
		if got, err := loopback(addr); err == nil {
			t.Errorf("%s accepted as %q", addr, got)
		}
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--addr", "0.0.0.0:8787"}, &out, &errs); code != 1 ||
		!strings.Contains(errs.String(), "remote access is disabled") {
		t.Error(code, errs.String())
	}
}
