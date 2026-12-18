//go:build !linux || android

package client

func applyRouteEgressRules(_ string, _ string, _ []string, _ []string) (bool, error) {
	return false, errRouteEgressUnsupported
}

func routeEgressAvailable() bool { return false }

func routeEgressIPv6Ready() bool { return false }
