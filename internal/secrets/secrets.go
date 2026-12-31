package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"strconv"
)

type Key [32]byte

func (k Key) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (k Key) Seal(chat int64, plain string) ([]byte, error) {
	a, err := k.gcm()
	if err != nil {
		return nil, err
	}
	return a.Seal(nil, nil, []byte(plain), []byte(strconv.FormatInt(chat, 10))), nil
}

func (k Key) Open(chat int64, data []byte) (string, error) {
	a, err := k.gcm()
	if err != nil {
		return "", err
	}
	plain, err := a.Open(nil, nil, data, []byte(strconv.FormatInt(chat, 10)))
	return string(plain), err
}
