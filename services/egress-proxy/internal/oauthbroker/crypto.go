package oauthbroker

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"io"
	"strings"

	"github.com/samber/oops"
)

const (
	// EncryptionKeyEnv is the environment variable holding the 32-byte AES-256-GCM key.
	EncryptionKeyEnv = "OAUTH_TOKEN_ENCRYPTION_KEY"
	aes256KeyBytes   = 32
)

// Cipher encrypts and decrypts OAuth2 tokens and PKCE verifiers using AES-256-GCM.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipherFromEnv constructs a Cipher from OAUTH_TOKEN_ENCRYPTION_KEY via getenv.
func NewCipherFromEnv(getenv func(string) string) (*Cipher, error) {
	if getenv == nil {
		return nil, oops.In(errDomain).New("getenv function is nil")
	}
	return NewCipher(getenv(EncryptionKeyEnv))
}

// NewCipher constructs an AES-256-GCM Cipher from a 32-byte base64 or hex key string.
func NewCipher(rawKey string) (*Cipher, error) {
	key, err := decodeKey(strings.TrimSpace(rawKey))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "create aes cipher")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "create gcm aead")
	}
	return &Cipher{aead: aead}, nil
}

func decodeKey(raw string) ([]byte, error) {
	if raw == "" {
		return nil, oops.In(errDomain).Errorf("%s is empty", EncryptionKeyEnv)
	}
	if len(raw) == aes256KeyBytes*2 {
		if b, err := hex.DecodeString(raw); err == nil && len(b) == aes256KeyBytes {
			return b, nil
		}
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(raw); err == nil && len(b) == aes256KeyBytes {
			return b, nil
		}
	}
	return nil, oops.In(errDomain).Errorf("%s must decode to exactly %d bytes (base64 or hex)", EncryptionKeyEnv, aes256KeyBytes)
}

// Encrypt seals plaintext with a fresh random nonce and returns nonce || ciphertext.
func (c *Cipher) Encrypt(plaintext string) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, oops.In(errDomain).New("cipher is not initialized")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "generate gcm nonce")
	}
	return c.aead.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// Decrypt opens nonce || ciphertext and returns the plaintext string.
func (c *Cipher) Decrypt(ciphertext []byte) (string, error) {
	if c == nil || c.aead == nil {
		return "", oops.In(errDomain).New("cipher is not initialized")
	}
	nonceSize := c.aead.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", oops.In(errDomain).New("ciphertext shorter than gcm nonce")
	}
	nonce, sealed := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plain, err := c.aead.Open(nil, nonce, sealed, nil)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "decrypt gcm ciphertext")
	}
	return string(plain), nil
}
