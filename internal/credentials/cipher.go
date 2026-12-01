package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"strings"
)

const prefix = "v1:"

// Cipher seals with the primary key. During a key rotation it also opens values sealed with the previous key.
type Cipher struct{ aead, previous cipher.AEAD }

// New accepts an empty previousKey outside a rotation.
func New(encodedKey, previousKey string) (*Cipher, error) {
	aead, err := newAEAD(encodedKey)
	if err != nil {
		return nil, errors.New("credential encryption key must be a base64-encoded 32-byte key")
	}
	c := &Cipher{aead: aead}
	if previousKey != "" {
		if c.previous, err = newAEAD(previousKey); err != nil {
			return nil, errors.New("previous credential encryption key must be a base64-encoded 32-byte key")
		}
	}
	return c, nil
}

func newAEAD(encodedKey string) (cipher.AEAD, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("invalid key")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Seal authenticates the purpose as well as the ciphertext, preventing cross-credential substitution.
func (c *Cipher) Seal(plaintext, purpose string) (string, error) {
	if c == nil {
		return "", errors.New("credential encryption is not configured")
	}
	//nolint:gosec // G407: NewGCMWithRandomNonce generates the nonce itself and requires a nil one here.
	return prefix + base64.StdEncoding.EncodeToString(c.aead.Seal(nil, nil, []byte(plaintext), []byte(purpose))), nil
}

func (c *Cipher) Open(envelope, purpose string) (string, error) {
	if c == nil {
		return "", errors.New("credential encryption is not configured")
	}
	if !strings.HasPrefix(envelope, prefix) {
		return "", errors.New("unsupported encrypted credential format")
	}
	ciphertext, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(envelope, prefix))
	if err != nil {
		return "", errors.New("encrypted credential is invalid")
	}
	plaintext, err := c.aead.Open(nil, nil, ciphertext, []byte(purpose))
	if err != nil && c.previous != nil {
		plaintext, err = c.previous.Open(nil, nil, ciphertext, []byte(purpose))
	}
	if err == nil {
		defer clear(plaintext)
		return string(plaintext), nil
	}
	return "", errors.New("credential could not be decrypted; check the encryption key")
}
