package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"strings"
)

const prefix = "v1:"

// Cipher seals with the primary key. During a key rotation it also opens values sealed with previous keys.
type Cipher struct {
	aead     cipher.AEAD
	previous []cipher.AEAD
}

func New(encodedKey string, previousKeys ...string) (*Cipher, error) {
	aead, err := newAEAD(encodedKey)
	if err != nil {
		return nil, err
	}
	c := &Cipher{aead: aead}
	for _, encoded := range previousKeys {
		previous, err := newAEAD(encoded)
		if err != nil {
			return nil, err
		}
		c.previous = append(c.previous, previous)
	}
	return c, nil
}

func newAEAD(encodedKey string) (cipher.AEAD, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("credential encryption key must be a base64-encoded 32-byte key")
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, errors.New("could not initialize credential encryption")
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, errors.New("could not initialize credential encryption")
	}
	return aead, nil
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
	for _, aead := range append([]cipher.AEAD{c.aead}, c.previous...) {
		plaintext, err := aead.Open(nil, nil, ciphertext, []byte(purpose))
		if err == nil {
			defer clear(plaintext)
			return string(plaintext), nil
		}
	}
	return "", errors.New("credential could not be decrypted; check the encryption key")
}
