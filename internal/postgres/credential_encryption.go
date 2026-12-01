package postgres

import "github.com/aryan-binazir/ride-home-router/internal/credentials"

func (s *Store) ConfigureCredentialEncryption(encodedKey, previousKey string) error {
	c, err := credentials.New(encodedKey, previousKey)
	if err != nil {
		return err
	}
	s.credentialCipher = c
	return nil
}
