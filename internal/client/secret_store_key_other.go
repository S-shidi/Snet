//go:build !windows

package client

func protectSecretKey(raw []byte) ([]byte, error) {
	return raw, nil
}

func unprotectSecretKey(data []byte) ([]byte, error) {
	return data, nil
}
