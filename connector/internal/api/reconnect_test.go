package api

// After a network change, an HTTP/2 connection that died without being
// closed must not be reused indefinitely.

import (
	"testing"
)

func TestTransportChecksConnectionHealth(t *testing.T) {
	if Transport.HTTP2 == nil || Transport.HTTP2.SendPingTimeout <= 0 || Transport.HTTP2.PingTimeout <= 0 {
		t.Fatalf("Transport sans contrôle de santé HTTP/2 : %+v", Transport.HTTP2)
	}
	if !Transport.ForceAttemptHTTP2 || Transport.Proxy == nil {
		t.Fatal("Transport doit garder les réglages du transport par défaut (HTTP/2, proxy)")
	}
}
