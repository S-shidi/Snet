//go:build !linux && !darwin && !windows

package client

// setupRelayGateway reports that the relay gateway mode is unavailable on
// this platform. The daemon reports the failure to the coordination server,
// so the routes delegated to this node stay pending instead of silently
// blackholing traffic.
func setupRelayGateway(_ relayGatewayPlan) error {
	return ErrRelayGatewayUnsupported
}

func teardownRelayGateway(_ []string) error { return nil }
