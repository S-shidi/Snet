package client

// netshRouteAddArgs builds an explicit active-store route add command. Windows
// netsh defaults to store=persistent, which would leave Snet tunnel routes in
// the Persistent Routes table after the adapter goes away.
func netshRouteAddArgs(family, prefix, iface string) []string {
	return []string{"interface", family, "add", "route", prefix, "interface=" + iface, "store=active"}
}

func netshRouteDeleteArgs(family, prefix, iface, store string) []string {
	return []string{"interface", family, "delete", "route", prefix, "interface=" + iface, "store=" + store}
}

func netshRouteDeleteStores() []string {
	return []string{"persistent", "active"}
}
