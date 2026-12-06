package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

var errCiphertextTooShort = errors.New("ciphertext too short")

func aesGCMEncrypt(key []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return hex.EncodeToString(sealed), nil
}

func aesGCMDecrypt(key []byte, cipherHex string) (string, error) {
	data, err := hex.DecodeString(cipherHex)
	if err != nil {
		return "", fmt.Errorf("hex decode: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("gcm: %w", err)
	}
	if len(data) < gcm.NonceSize() {
		return "", errCiphertextTooShort
	}
	nonce, ct := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func ParseCredentialKey(hexKey string) ([]byte, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("ARTEX_CREDENTIAL_KEY: invalid hex: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("ARTEX_CREDENTIAL_KEY: expected 32 bytes (64 hex chars), got %d bytes", len(key))
	}
	return key, nil
}

// SealSecret and OpenSecret expose the credential cipher to the API (fork addition, api/models.go:
// model logins and API keys use the same AES-GCM and ARTEX_CREDENTIAL_KEY as engagement credentials).
func SealSecret(key []byte, plaintext string) (string, error) { return aesGCMEncrypt(key, plaintext) }

// OpenSecret reverses SealSecret.
func OpenSecret(key []byte, sealed string) (string, error) { return aesGCMDecrypt(key, sealed) }
