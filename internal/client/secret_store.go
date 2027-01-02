package client

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	secretCipherPrefix = "enc:v1:"
	secretKeyFileName  = ".snet-secrets.key"
)

// secretBox encrypts saved SSH/AI credentials at rest. The encryption key is
// kept in a sibling file protected with 0600 on Unix and DPAPI on Windows.
type secretBox struct {
	aead cipher.AEAD
}

func secretKeyPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), secretKeyFileName)
}

func loadSecretBox(configPath string) (*secretBox, error) {
	keyPath := secretKeyPath(configPath)
	wrapped, err := os.ReadFile(keyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New("SSH 凭据密钥文件缺失，无法解密已保存的 SSH 凭据")
		}
		return nil, fmt.Errorf("读取 SSH 凭据密钥失败：%w", err)
	}
	raw, err := unprotectSecretKey(wrapped)
	if err != nil {
		return nil, fmt.Errorf("解密 SSH 凭据密钥失败：%w", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return nil, fmt.Errorf("设置 SSH 凭据密钥权限失败：%w", err)
	}
	return newSecretBoxFromKey(raw)
}

func loadOrCreateSecretBox(configPath string) (*secretBox, error) {
	box, err := loadSecretBox(configPath)
	if err == nil {
		return box, nil
	}
	keyPath := secretKeyPath(configPath)
	if _, statErr := os.Stat(keyPath); !os.IsNotExist(statErr) {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return nil, err
	}
	wrapped, err := protectSecretKey(raw)
	if err != nil {
		return nil, fmt.Errorf("保护 SSH 凭据密钥失败：%w", err)
	}
	if err := writeSecretFileAtomic(keyPath, wrapped, 0o600); err != nil {
		return nil, fmt.Errorf("保存 SSH 凭据密钥失败：%w", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return nil, fmt.Errorf("设置 SSH 凭据密钥权限失败：%w", err)
	}
	return newSecretBoxFromKey(raw)
}

func newSecretBoxFromKey(raw []byte) (*secretBox, error) {
	if len(raw) != 32 {
		return nil, errors.New("SSH 凭据密钥格式无效")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &secretBox{aead: aead}, nil
}

func (b *secretBox) seal(plaintext, aad string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := b.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return secretCipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (b *secretBox) open(value, aad string) (string, error) {
	if value == "" || !strings.HasPrefix(value, secretCipherPrefix) {
		return value, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, secretCipherPrefix))
	if err != nil {
		return "", errors.New("SSH 凭据密文格式无效")
	}
	nonceSize := b.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("SSH 凭据密文长度无效")
	}
	plain, err := b.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte(aad))
	if err != nil {
		return "", errors.New("SSH 凭据解密失败，请确认配置与密钥文件匹配")
	}
	return string(plain), nil
}

func writeSecretFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".snet-secret-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return err
		}
		if renameErr := os.Rename(tmpName, path); renameErr != nil {
			return renameErr
		}
	}
	return nil
}

func sshSecretAAD(profileKey, field string) string {
	return "ssh-profile:" + profileKey + ":" + field
}

func (c *Config) sealSecrets(box *secretBox) (*Config, bool, error) {
	if c == nil {
		return nil, false, nil
	}
	hasSecrets := strings.TrimSpace(c.SSHAI.APIKey) != ""
	for _, p := range c.SSHProfiles {
		if p.Password != "" || p.PrivateKey != "" || p.Passphrase != "" {
			hasSecrets = true
			break
		}
	}
	if !hasSecrets || box == nil {
		copied := *c
		return &copied, false, nil
	}
	copied := *c
	if len(c.SSHProfiles) > 0 {
		copied.SSHProfiles = make(map[string]SSHProfile, len(c.SSHProfiles))
		for key, p := range c.SSHProfiles {
			sealed := p
			var err error
			if sealed.Password, err = box.seal(p.Password, sshSecretAAD(key, "password")); err != nil {
				return nil, false, err
			}
			if sealed.PrivateKey, err = box.seal(p.PrivateKey, sshSecretAAD(key, "privateKey")); err != nil {
				return nil, false, err
			}
			if sealed.Passphrase, err = box.seal(p.Passphrase, sshSecretAAD(key, "passphrase")); err != nil {
				return nil, false, err
			}
			copied.SSHProfiles[key] = sealed
		}
	}
	if strings.TrimSpace(c.SSHAI.APIKey) != "" {
		sealedKey, err := box.seal(c.SSHAI.APIKey, "ssh-ai:apiKey")
		if err != nil {
			return nil, false, err
		}
		copied.SSHAI = c.SSHAI
		copied.SSHAI.APIKey = sealedKey
	}
	return &copied, true, nil
}

func configHasEncryptedSecrets(c *Config) bool {
	if c == nil {
		return false
	}
	if strings.HasPrefix(c.SSHAI.APIKey, secretCipherPrefix) {
		return true
	}
	for _, p := range c.SSHProfiles {
		if strings.HasPrefix(p.Password, secretCipherPrefix) ||
			strings.HasPrefix(p.PrivateKey, secretCipherPrefix) ||
			strings.HasPrefix(p.Passphrase, secretCipherPrefix) {
			return true
		}
	}
	return false
}

func (c *Config) decryptSecrets(box *secretBox) (encryptedSeen bool, plaintextSeen bool, err error) {
	if c == nil {
		return false, false, nil
	}
	decryptField := func(value, aad string) (string, bool, bool, error) {
		if value == "" {
			return "", false, false, nil
		}
		if !strings.HasPrefix(value, secretCipherPrefix) {
			return value, false, true, nil
		}
		if box == nil {
			return "", true, false, errors.New("SSH 凭据密钥文件缺失，无法解密已保存的 SSH 凭据")
		}
		plain, err := box.open(value, aad)
		if err != nil {
			return "", true, false, err
		}
		return plain, true, false, nil
	}
	for key, p := range c.SSHProfiles {
		updated := p
		var enc, plain bool
		if updated.Password, enc, plain, err = decryptField(p.Password, sshSecretAAD(key, "password")); err != nil {
			return encryptedSeen, plaintextSeen, err
		}
		encryptedSeen = encryptedSeen || enc
		plaintextSeen = plaintextSeen || plain
		if updated.PrivateKey, enc, plain, err = decryptField(p.PrivateKey, sshSecretAAD(key, "privateKey")); err != nil {
			return encryptedSeen, plaintextSeen, err
		}
		encryptedSeen = encryptedSeen || enc
		plaintextSeen = plaintextSeen || plain
		if updated.Passphrase, enc, plain, err = decryptField(p.Passphrase, sshSecretAAD(key, "passphrase")); err != nil {
			return encryptedSeen, plaintextSeen, err
		}
		encryptedSeen = encryptedSeen || enc
		plaintextSeen = plaintextSeen || plain
		c.SSHProfiles[key] = updated
	}
	apiKey, enc, plain, err := decryptField(c.SSHAI.APIKey, "ssh-ai:apiKey")
	if err != nil {
		return encryptedSeen, plaintextSeen, err
	}
	c.SSHAI.APIKey = apiKey
	encryptedSeen = encryptedSeen || enc
	plaintextSeen = plaintextSeen || plain
	return encryptedSeen, plaintextSeen, nil
}

func loadOrCreateSecretBoxIfNeeded(c *Config, configPath string) (*secretBox, error) {
	if c == nil {
		return nil, nil
	}
	need := strings.TrimSpace(c.SSHAI.APIKey) != ""
	if !need {
		for _, p := range c.SSHProfiles {
			if p.Password != "" || p.PrivateKey != "" || p.Passphrase != "" {
				need = true
				break
			}
		}
	}
	if !need {
		return nil, nil
	}
	return loadOrCreateSecretBox(configPath)
}
