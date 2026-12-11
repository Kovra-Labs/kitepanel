package offsite

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/argon2"
)

// Encrypted backup format (".kpenc"):
//
//	"KPENC1\n\x00" | salt (16) | chunks
//	chunk = length (uint32 BE) | AES-256-GCM(plaintext <= 1 MiB)
//
// The key is argon2id(passphrase, salt). Each chunk's nonce is its number, and the last
// chunk is marked in the nonce, so reordered, cut or extended files fail to decrypt.
const (
	magic     = "KPENC1\n\x00"
	saltLen   = 16
	chunkSize = 1 << 20
	// EncryptedExt is added to the object name of an encrypted backup.
	EncryptedExt  = ".kpenc"
	MinPassphrase = 12
)

var ErrPassphrase = errors.New("wrong passphrase or damaged file")

func deriveKey(pass string, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(pass), salt, 3, 64*1024, 2, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonce(n uint64, last bool) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b, n)
	if last {
		b[11] = 1
	}
	return b
}

// Encrypt copies r to w encrypted with the passphrase.
func Encrypt(w io.Writer, r io.Reader, pass string) error {
	if len(pass) < MinPassphrase {
		return errors.New("the passphrase is too short")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	aead, err := deriveKey(pass, salt)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 1<<16)
	bw.WriteString(magic)
	bw.Write(salt)
	buf := make([]byte, chunkSize)
	next := make([]byte, chunkSize)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return err
	}
	var hdr [4]byte
	for i := uint64(0); ; i++ {
		// Read ahead to know whether this chunk is the last one.
		m, rerr := io.ReadFull(r, next)
		if rerr != nil && rerr != io.ErrUnexpectedEOF && rerr != io.EOF {
			return rerr
		}
		last := m == 0
		sealed := aead.Seal(nil, nonce(i, last), buf[:n], nil)
		binary.BigEndian.PutUint32(hdr[:], uint32(len(sealed)))
		bw.Write(hdr[:])
		if _, err := bw.Write(sealed); err != nil {
			return err
		}
		if last {
			return bw.Flush()
		}
		buf, next, n = next, buf, m
	}
}

// Decrypt copies an encrypted stream to w. A wrong passphrase fails on the first chunk.
func Decrypt(w io.Writer, r io.Reader, pass string) error {
	br := bufio.NewReaderSize(r, 1<<16)
	head := make([]byte, len(magic)+saltLen)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(magic)]) != magic {
		return errors.New("not a KitePanel encrypted backup")
	}
	aead, err := deriveKey(pass, head[len(magic):])
	if err != nil {
		return err
	}
	var hdr [4]byte
	buf := make([]byte, chunkSize+aead.Overhead())
	for i := uint64(0); ; i++ {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return ErrPassphrase // ended before the last chunk
		}
		ln := binary.BigEndian.Uint32(hdr[:])
		if ln < uint32(aead.Overhead()) || ln > uint32(len(buf)) {
			return ErrPassphrase
		}
		if _, err := io.ReadFull(br, buf[:ln]); err != nil {
			return ErrPassphrase
		}
		last := false
		plain, err := aead.Open(buf[:0:0], nonce(i, false), buf[:ln], nil)
		if err != nil {
			if plain, err = aead.Open(buf[:0:0], nonce(i, true), buf[:ln], nil); err != nil {
				return ErrPassphrase
			}
			last = true
		}
		if _, err := w.Write(plain); err != nil {
			return err
		}
		if last {
			if _, err := br.ReadByte(); err != io.EOF {
				return ErrPassphrase // data after the last chunk
			}
			return nil
		}
	}
}
