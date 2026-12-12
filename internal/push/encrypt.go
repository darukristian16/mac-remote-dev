package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// recordSize is the largest record a push service must take (RFC 8291 section 4).
const recordSize = 4096

// encrypt makes the body of a push (RFC 8291, one aes128gcm record of RFC 8188) that only the
// browser holding uaPublic's private key and auth can read. sender and salt are new for every push.
func encrypt(plain, uaPublic, auth []byte, sender *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	shared, err := sender.ECDH(ua)
	if err != nil {
		return nil, err
	}
	from := sender.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(uaPublic)+string(from), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// The header (salt, record size, sender's key), the text and the last record's delimiter, 2.
	if len(plain)+1+gcm.Overhead()+len(salt)+5+len(from) > recordSize {
		return nil, errors.New("the notification is too long")
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(from)))
	out = append(out, from...)
	return gcm.Seal(out, nonce, append(append([]byte{}, plain...), 2), nil), nil
}
