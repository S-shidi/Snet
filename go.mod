module github.com/S-shidi/snet

go 1.26.4

require (
	github.com/huin/goupnp v1.3.0
	golang.org/x/crypto v0.55.0
	golang.org/x/sys v0.47.0
	golang.zx2c4.com/wireguard v0.0.0-20260522210424-ecfc5a8d5446
)

require (
	golang.org/x/mobile v0.0.0-20260820023541-8e8303b9da6c // indirect
	golang.org/x/mod v0.39.0 // indirect
	golang.org/x/net v0.58.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/tools v0.49.0 // indirect
	golang.zx2c4.com/wintun v0.0.0-20230126152724-0fa3db229ce2 // indirect
)

tool golang.org/x/mobile/cmd/gobind

require github.com/S-shidi/snet/shared v1.3.10-test1

replace github.com/S-shidi/snet/shared => ./shared
