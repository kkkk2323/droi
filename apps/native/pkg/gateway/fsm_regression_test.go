package gateway

import (
	"testing"
)

func TestGatewayReconcileRelayRespectsRemoteOff(t *testing.T) {
	relaySrv := startRelay(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})

	opts := baseOptions(startStandInDaemon(t))
	opts.RemoteAccess = true
	opts.Relay = func() RelayConfig {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return RelayConfig{URL: relaySrv.URL, ID: testRelayID}
	}

	// Start with Relay nil first so Start()'s SetRemoteAccess(true) returns immediately,
	// then install the slow Relay callback.
	slowRelay := opts.Relay
	opts.Relay = nil
	g := startGateway(t, opts)
	g.opts.Relay = slowRelay

	reconcileDone := make(chan struct{})
	go func() {
		g.ReconcileRelay()
		close(reconcileDone)
	}()
	<-entered
	g.SetRemoteAccess(false)
	close(release)
	<-reconcileDone

	if g.RemoteAccess() {
		t.Fatal("RemoteAccess unexpectedly true")
	}
	if st := g.RelayState(); st.Status != RelayOff {
		t.Fatalf("Relay running while RemoteAccess=false: %+v", st)
	}
	if addr := g.RelayAddress(); addr != "" {
		t.Fatalf("RelayAddress=%q while RemoteAccess=false", addr)
	}
}
