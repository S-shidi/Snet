//go:build !linux || android

package client

func applyRouteEgressRules(_, _, _ string, _ int, _ []string, _ []string) (bool, error) {
	return false, errRouteEgressUnsupported
}

func routeEgressAvailable() bool { return false }

func routeEgressIPv6Ready() bool { return false }

func reconcileRouteEgressHostFirewall(_ bool) error { return nil }
